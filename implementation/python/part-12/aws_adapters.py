"""AWS adapters. Every AWS client is injected; boto3 is imported lazily.

- AWSExecutionRepository: DynamoDB conditional claim, lease expiry, fencing, finish/receipt.
- OutboxPublisher: pending-outbox GSI query, pointer-only SQS publish, conditional PUBLISHED mark.
- OPAHTTPPolicy: OPA Data API client that fails closed.
- BedrockConverseModel: Converse API with a deployment-fixed model identifier.
"""
from __future__ import annotations

import json
from decimal import Decimal
from typing import Any, Callable, Mapping
from urllib import error as urlerror
from urllib import request as urlrequest

import trace_context
from durable_execution import (
    ModelResult,
    ModelTimeout,
    ModelTransient,
    PolicyDecision,
    PolicyMalformed,
    PolicyUnavailable,
    StaleLease,
    TaskEnvelope,
    TaskRecord,
    pointer_body,
)


def error_code(exc: Exception) -> str:
    response = getattr(exc, "response", None) or {}
    return str(response.get("Error", {}).get("Code", ""))


def _serializer() -> Any:
    from boto3.dynamodb.types import TypeSerializer  # lazy: boto3 only needed at runtime
    return TypeSerializer()


def _deserializer() -> Any:
    from boto3.dynamodb.types import TypeDeserializer
    return TypeDeserializer()


def _plain(item: Mapping[str, Any]) -> dict[str, Any]:
    deser = _deserializer()
    return {k: deser.deserialize(v) for k, v in item.items()}


def _num(value: float | int) -> dict[str, str]:
    return {"N": str(Decimal(str(value)))}


class AWSExecutionRepository:
    """Task state in DynamoDB. All transitions are single conditional UpdateItem calls."""

    def __init__(self, dynamodb_client: Any, table_name: str) -> None:
        self._ddb = dynamodb_client
        self._table = table_name

    def _key(self, tenant_id: str, task_id: str) -> dict[str, Any]:
        return {"tenant_id": {"S": tenant_id}, "task_id": {"S": task_id}}

    def get(self, tenant_id: str, task_id: str) -> dict[str, Any] | None:
        response = self._ddb.get_item(TableName=self._table, Key=self._key(tenant_id, task_id),
                                      ConsistentRead=True)
        item = response.get("Item")
        return _plain(item) if item else None

    def claim(self, tenant_id: str, task_id: str, now: float, lease_seconds: float) -> TaskRecord | None:
        try:
            response = self._ddb.update_item(
                TableName=self._table,
                Key=self._key(tenant_id, task_id),
                UpdateExpression=("SET #s = :running, fence = if_not_exists(fence, :zero) + :one, "
                                  "attempt = if_not_exists(attempt, :zero) + :one, lease_expires_at = :lease"),
                ConditionExpression=("attribute_exists(task_id) AND (#s IN (:pending, :retryable) "
                                     "OR (#s = :running AND lease_expires_at <= :now))"),
                ExpressionAttributeNames={"#s": "status"},
                ExpressionAttributeValues={
                    ":running": {"S": "RUNNING"}, ":pending": {"S": "PENDING"},
                    ":retryable": {"S": "RETRYABLE"}, ":zero": _num(0), ":one": _num(1),
                    ":now": _num(now), ":lease": _num(now + lease_seconds),
                },
                ReturnValues="ALL_NEW",
            )
        except Exception as exc:  # noqa: BLE001
            if error_code(exc) == "ConditionalCheckFailedException":
                return None
            raise
        attrs = _plain(response["Attributes"])
        return TaskRecord(tenant_id=tenant_id, task_id=task_id, envelope=attrs["envelope"],
                          status=attrs["status"], fence=int(attrs["fence"]),
                          attempt=int(attrs["attempt"]), lease_expires_at=float(attrs["lease_expires_at"]))

    def renew(self, tenant_id: str, task_id: str, fence: int, now: float, lease_seconds: float) -> bool:
        try:
            self._ddb.update_item(
                TableName=self._table,
                Key=self._key(tenant_id, task_id),
                UpdateExpression="SET lease_expires_at = :lease",
                ConditionExpression="#s = :running AND fence = :fence AND lease_expires_at > :now",
                ExpressionAttributeNames={"#s": "status"},
                ExpressionAttributeValues={":running": {"S": "RUNNING"}, ":fence": _num(fence),
                                           ":now": _num(now), ":lease": _num(now + lease_seconds)},
            )
        except Exception as exc:  # noqa: BLE001
            if error_code(exc) == "ConditionalCheckFailedException":
                return False
            raise
        return True

    def complete(self, tenant_id: str, task_id: str, fence: int, outcome: str, now: float,
                 receipt: dict[str, Any] | None = None) -> None:
        values: dict[str, Any] = {":running": {"S": "RUNNING"}, ":fence": _num(fence),
                                  ":now": _num(now), ":outcome": {"S": outcome}, ":zero": _num(0)}
        update = "SET #s = :outcome, lease_expires_at = :zero"
        if receipt is not None:
            update += ", receipt = :receipt"
            values[":receipt"] = _serializer().serialize(receipt)
        try:
            self._ddb.update_item(
                TableName=self._table,
                Key=self._key(tenant_id, task_id),
                UpdateExpression=update,
                ConditionExpression="#s = :running AND fence = :fence AND lease_expires_at > :now",
                ExpressionAttributeNames={"#s": "status"},
                ExpressionAttributeValues=values,
            )
        except Exception as exc:  # noqa: BLE001
            if error_code(exc) == "ConditionalCheckFailedException":
                raise StaleLease("fence does not match the current claim") from exc
            raise


CONTEXT_ATTRIBUTE = "eaip-context"
TASK_ACTION = "task.execute"


class OutboxPublisher:
    """Publishes pointer-only messages from the pending outbox. Delivery is at-least-once.

    With a context signer, each message also carries a signed execution context as the
    `eaip-context` SQS message attribute. The subject comes from the durable task record
    (strongly consistent read), never from the outbox item or any model output. Outbox items
    whose task record has no requester are not sent and stay PENDING.
    """

    def __init__(self, dynamodb_client: Any, sqs_client: Any, outbox_table: str, index_name: str,
                 queue_url: str, local_trace: trace_context.TraceContext | None = None,
                 page_limit: int = 25, context_signer: Any | None = None, task_table: str | None = None,
                 policy_revision: str | None = None) -> None:
        if context_signer is not None and not (task_table and policy_revision):
            raise ValueError("signed publishing requires task_table and policy_revision")
        self._ddb = dynamodb_client
        self._sqs = sqs_client
        self._table = outbox_table
        self._index = index_name
        self._queue_url = queue_url
        self._local_trace = local_trace
        self._page_limit = page_limit
        self._signer = context_signer
        self._task_table = task_table
        self._policy_revision = policy_revision

    def publish_pending(self, max_pages: int = 5) -> int:
        published = 0
        start_key: dict[str, Any] | None = None
        for _ in range(max_pages):
            kwargs: dict[str, Any] = {
                "TableName": self._table,
                "IndexName": self._index,
                "KeyConditionExpression": "publish_status = :pending",
                "ExpressionAttributeValues": {":pending": {"S": "PENDING"}},
                "Limit": self._page_limit,
            }
            if start_key:
                kwargs["ExclusiveStartKey"] = start_key
            response = self._ddb.query(**kwargs)
            for raw in response.get("Items", []):
                if self._publish(_plain(raw)):
                    published += 1
            start_key = response.get("LastEvaluatedKey")
            if not start_key:
                break
        return published

    def _durable_requester(self, tenant_id: str, task_id: str) -> str | None:
        response = self._ddb.get_item(TableName=self._task_table, ConsistentRead=True,
                                      Key={"tenant_id": {"S": tenant_id}, "task_id": {"S": task_id}})
        item = response.get("Item")
        if not item:
            return None
        envelope = _plain(item).get("envelope")
        requester = envelope.get("requester") if isinstance(envelope, dict) else None
        return requester if isinstance(requester, str) and requester.strip() else None

    def _publish(self, item: Mapping[str, Any]) -> bool:
        persisted = trace_context.TraceContext.from_fields(item.get("traceparent"), item.get("tracestate"))
        context = trace_context.choose_context(persisted, self._local_trace)
        send: dict[str, Any] = {"QueueUrl": self._queue_url,
                                "MessageBody": pointer_body(item["tenant_id"], item["task_id"])}
        attributes = trace_context.to_message_attributes(context)
        if self._signer is not None:
            requester = self._durable_requester(item["tenant_id"], item["task_id"])
            if requester is None:
                return False  # no trusted subject: do not send, leave the outbox item PENDING
            token = self._signer.sign(subject=requester, tenant_id=item["tenant_id"], action=TASK_ACTION,
                                      resource_id=item["task_id"], policy_revision=self._policy_revision)
            attributes = dict(attributes or {})
            attributes[CONTEXT_ATTRIBUTE] = {"DataType": "String",
                                             "StringValue": json.dumps(token, sort_keys=True, separators=(",", ":"))}
        if attributes:
            send["MessageAttributes"] = attributes
        self._sqs.send_message(**send)
        try:
            self._ddb.update_item(
                TableName=self._table,
                Key={"tenant_id": {"S": item["tenant_id"]}, "event_id": {"S": item["event_id"]}},
                UpdateExpression="SET publish_status = :published",
                ConditionExpression="publish_status = :pending",
                ExpressionAttributeValues={":published": {"S": "PUBLISHED"}, ":pending": {"S": "PENDING"}},
            )
        except Exception as exc:  # noqa: BLE001
            if error_code(exc) != "ConditionalCheckFailedException":
                raise  # another publisher already marked it; that is not an error
        return True


class OPAHTTPPolicy:
    """OPA Data API client. Every failure path refuses the task."""

    def __init__(self, base_url: str, policy_path: str = "/v1/data/eaip/worker/allow",
                 post: Callable[[str, bytes], bytes] | None = None, timeout: float = 2.0) -> None:
        self._url = base_url.rstrip("/") + policy_path
        self._post = post or self._default_post
        self._timeout = timeout

    def _default_post(self, url: str, body: bytes) -> bytes:
        req = urlrequest.Request(url, data=body, headers={"Content-Type": "application/json"}, method="POST")
        with urlrequest.urlopen(req, timeout=self._timeout) as resp:  # noqa: S310 - configured internal URL
            return resp.read()

    def decide(self, envelope: TaskEnvelope) -> PolicyDecision:
        # Typed input matching eaip/worker/allow.rego: principal, action, resource. Intent and
        # task input are deliberately not sent to the policy engine.
        body = json.dumps({"input": {
            "principal": {"tenant_id": envelope.tenant_id, "subject": envelope.requester},
            "action": "tool:execute",
            "resource": {"tenant_id": envelope.tenant_id, "requester": envelope.requester,
                         "task_id": envelope.task_id},
        }}).encode("utf-8")
        try:
            raw = self._post(self._url, body)
        except (urlerror.URLError, TimeoutError, OSError) as exc:
            raise PolicyUnavailable("OPA transport failure") from exc
        try:
            data = json.loads(raw)
        except (json.JSONDecodeError, TypeError, UnicodeDecodeError) as exc:
            raise PolicyMalformed("OPA returned non-JSON") from exc
        result = data.get("result") if isinstance(data, dict) else None
        if not isinstance(result, dict) or not isinstance(result.get("allow"), bool):
            raise PolicyMalformed("missing or non-boolean allow")
        # The bundle returns decision_id inside the decision object; a top-level id is also accepted.
        decision_id = data.get("decision_id") or result.get("decision_id")
        if not isinstance(decision_id, str) or not decision_id:
            raise PolicyMalformed("missing decision_id")
        return PolicyDecision(allowed=result["allow"], decision_id=decision_id)


class BedrockConverseModel:
    """Bedrock Converse client. The model identifier is fixed at deployment; tasks cannot choose it."""

    def __init__(self, bedrock_runtime_client: Any, model_id: str, max_output_tokens: int = 1024) -> None:
        if not model_id:
            raise ValueError("model_id is required")
        if not 1 <= max_output_tokens <= 4096:
            raise ValueError("max_output_tokens must be between 1 and 4096")
        self._client = bedrock_runtime_client
        self._model_id = model_id
        self._max_tokens = max_output_tokens

    def invoke(self, envelope: TaskEnvelope) -> ModelResult:
        prompt = f"{envelope.intent}\n\n{json.dumps(envelope.input, sort_keys=True)}"
        try:
            response = self._client.converse(
                modelId=self._model_id,
                messages=[{"role": "user", "content": [{"text": prompt}]}],
                inferenceConfig={"maxTokens": self._max_tokens},
            )
        except Exception as exc:  # noqa: BLE001
            code = error_code(exc)
            if code in ("ThrottlingException", "ServiceUnavailableException", "InternalServerException"):
                raise ModelTransient(code) from exc
            if code in ("ModelTimeoutException", "ReadTimeoutError") or type(exc).__name__ == "ReadTimeoutError":
                raise ModelTimeout(code) from exc
            raise
        text = response["output"]["message"]["content"][0]["text"]
        return ModelResult(model_id=self._model_id, text=text)
