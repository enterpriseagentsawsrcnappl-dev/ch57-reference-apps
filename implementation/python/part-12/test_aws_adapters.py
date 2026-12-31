"""Tests for aws_adapters with fake injected clients. No AWS calls, no credentials."""
import json

import pytest

import trace_context
from aws_adapters import (
    AWSExecutionRepository,
    BedrockConverseModel,
    OPAHTTPPolicy,
    OutboxPublisher,
)
from durable_execution import (
    ModelTimeout,
    ModelTransient,
    PolicyMalformed,
    PolicyUnavailable,
    StaleLease,
    TaskEnvelope,
)
from urllib import error as urlerror

VALID_TRACEPARENT = "00-4bf92f3577b34da6a3ce929d0e0e4736-00f067aa0ba902b7-01"


class ClientError(Exception):
    def __init__(self, code):
        super().__init__(code)
        self.response = {"Error": {"Code": code}}


class FakeDynamo:
    def __init__(self, fail_code=None, attributes=None, query_items=None):
        self.fail_code = fail_code
        self.attributes = attributes
        self.query_items = query_items or []
        self.updates = []
        self.queries = []

    def update_item(self, **kwargs):
        self.updates.append(kwargs)
        if self.fail_code:
            raise ClientError(self.fail_code)
        return {"Attributes": self.attributes or {}}

    def query(self, **kwargs):
        self.queries.append(kwargs)
        return {"Items": self.query_items}

    def get_item(self, **kwargs):
        return {}


def claimed_attributes(fence="1"):
    return {
        "status": {"S": "RUNNING"}, "fence": {"N": fence}, "attempt": {"N": "1"},
        "lease_expires_at": {"N": "1030"},
        "envelope": {"M": {"tenant_id": {"S": "tenant-a"}, "task_id": {"S": "task-1"},
                           "requester": {"S": "user-1"}, "intent": {"S": "summarize"},
                           "input": {"M": {"doc": {"S": "d1"}}}}},
    }


def test_claim_is_one_conditional_update_that_increments_fence_and_lease():
    ddb = FakeDynamo(attributes=claimed_attributes())
    record = AWSExecutionRepository(ddb, "tasks").claim("tenant-a", "task-1", now=1000, lease_seconds=30)
    update = ddb.updates[0]
    assert "fence = if_not_exists(fence, :zero) + :one" in update["UpdateExpression"]
    assert "lease_expires_at <= :now" in update["ConditionExpression"]
    assert record.fence == 1 and record.status == "RUNNING"
    assert record.envelope["task_id"] == "task-1"


def test_claim_returns_none_when_another_worker_holds_an_unexpired_lease():
    assert AWSExecutionRepository(FakeDynamo(fail_code="ConditionalCheckFailedException"), "tasks") \
        .claim("tenant-a", "task-1", now=1000, lease_seconds=30) is None


def test_stale_completion_raises_stale_lease_instead_of_overwriting():
    repo = AWSExecutionRepository(FakeDynamo(fail_code="ConditionalCheckFailedException"), "tasks")
    with pytest.raises(StaleLease):
        repo.complete("tenant-a", "task-1", fence=1, outcome="SUCCEEDED", now=1000)


def test_other_dynamodb_errors_are_not_swallowed():
    repo = AWSExecutionRepository(FakeDynamo(fail_code="ProvisionedThroughputExceededException"), "tasks")
    with pytest.raises(ClientError):
        repo.renew("tenant-a", "task-1", fence=1, now=1000, lease_seconds=30)


def test_outbox_publishes_pointer_only_and_marks_published_conditionally():
    item = {"tenant_id": {"S": "tenant-a"}, "event_id": {"S": "evt-1"}, "task_id": {"S": "task-1"},
            "publish_status": {"S": "PENDING"}}
    ddb = FakeDynamo(query_items=[item])

    class SQS:
        sent = []

        def send_message(self, **kwargs):
            self.sent.append(kwargs)

    sqs = SQS()
    count = OutboxPublisher(ddb, sqs, "outbox", "publish_status-index", "q").publish_pending(max_pages=1)
    assert count == 1
    assert json.loads(sqs.sent[0]["MessageBody"])["task_id"] == "task-1"
    assert "MessageAttributes" not in sqs.sent[0]
    assert ddb.updates[0]["ConditionExpression"] == "publish_status = :pending"
    assert ddb.queries[0]["IndexName"] == "publish_status-index"


def test_outbox_prefers_persisted_trace_context_over_publisher_local():
    item = {"tenant_id": {"S": "tenant-a"}, "event_id": {"S": "evt-1"}, "task_id": {"S": "task-1"},
            "traceparent": {"S": VALID_TRACEPARENT}}
    ddb = FakeDynamo(query_items=[item])

    class SQS:
        sent = []

        def send_message(self, **kwargs):
            self.sent.append(kwargs)

    sqs = SQS()
    local = trace_context.TraceContext.from_fields("00-" + "c" * 32 + "-" + "d" * 16 + "-01")
    OutboxPublisher(ddb, sqs, "outbox", "idx", "q", local_trace=local).publish_pending(max_pages=1)
    assert sqs.sent[0]["MessageAttributes"]["traceparent"]["StringValue"] == VALID_TRACEPARENT


def opa_envelope():
    return TaskEnvelope(tenant_id="tenant-a", task_id="task-1", requester="user-1",
                        intent="summarize", input={})


def test_opa_transport_failure_fails_closed_as_unavailable():
    def boom(url, body):
        raise urlerror.URLError("refused")

    with pytest.raises(PolicyUnavailable):
        OPAHTTPPolicy("http://opa.internal.example:8181", post=boom).decide(opa_envelope())


def test_opa_missing_decision_id_or_allow_is_malformed():
    no_id = lambda url, body: json.dumps({"result": {"allow": True}}).encode()
    bad_allow = lambda url, body: json.dumps({"decision_id": "d", "result": {"allow": "yes"}}).encode()
    with pytest.raises(PolicyMalformed):
        OPAHTTPPolicy("http://opa", post=no_id).decide(opa_envelope())
    with pytest.raises(PolicyMalformed):
        OPAHTTPPolicy("http://opa", post=bad_allow).decide(opa_envelope())


def test_opa_explicit_deny_is_returned_as_a_denial_with_decision_id():
    deny = lambda url, body: json.dumps({"decision_id": "dec-9", "result": {"allow": False}}).encode()
    decision = OPAHTTPPolicy("http://opa", post=deny).decide(opa_envelope())
    assert (decision.allowed, decision.decision_id) == (False, "dec-9")


class FakeBedrock:
    def __init__(self, exc=None):
        self.exc = exc
        self.kwargs = None

    def converse(self, **kwargs):
        self.kwargs = kwargs
        if self.exc:
            raise self.exc
        return {"output": {"message": {"role": "assistant", "content": [{"text": "ok"}]}}}


def test_bedrock_uses_the_deployment_fixed_model_and_bounded_tokens():
    client = FakeBedrock()
    model = BedrockConverseModel(client, "deployment-model-id", max_output_tokens=512)
    result = model.invoke(opa_envelope())
    assert client.kwargs["modelId"] == "deployment-model-id"
    assert client.kwargs["inferenceConfig"] == {"maxTokens": 512}
    assert result.text == "ok"


def test_bedrock_maps_throttling_to_transient_and_timeouts_to_reconciliation():
    with pytest.raises(ModelTransient):
        BedrockConverseModel(FakeBedrock(ClientError("ThrottlingException")), "m").invoke(opa_envelope())
    with pytest.raises(ModelTimeout):
        BedrockConverseModel(FakeBedrock(ClientError("ModelTimeoutException")), "m").invoke(opa_envelope())


def test_bedrock_rejects_unbounded_output_configuration():
    with pytest.raises(ValueError):
        BedrockConverseModel(FakeBedrock(), "m", max_output_tokens=100000)
