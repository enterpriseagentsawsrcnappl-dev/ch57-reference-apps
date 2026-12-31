#!/usr/bin/env python3
"""SQS long-polling worker runtime.

Bounded receives, visibility heartbeats, poison-message retention (messages past
the receive limit or malformed are not deleted, so the DLQ redrive policy moves
them), graceful SIGTERM/SIGINT stop, and privacy-safe CloudWatch Embedded Metric
Format output. Tenant and task IDs never appear in metrics.
"""
from __future__ import annotations

import argparse
import json
import os
import signal
import sys
import threading
import time
from contextlib import contextmanager
from typing import Any, Callable, Iterator, Mapping

import trace_context
from durable_execution import InvalidEnvelope, WorkerResult, parse_pointer, periodic
from signed_execution_context import (
    ContextRejected,
    ContextVerifier,
    DynamoDBReplayGuard,
    KMSMacBackend,
    strict_mode_settings,
)

METRIC_NAMESPACE = "EAIP/Worker"
ALLOWED_DIMENSIONS = frozenset({"Outcome", "Component"})
MAX_BATCH = 10

Handler = Callable[[str, str, Any], WorkerResult]


def emf_metric(name: str, value: float, unit: str = "Count",
               dimensions: Mapping[str, str] | None = None, now_ms: int | None = None) -> str:
    """One Embedded Metric Format log line. Only allowlisted dimension names are kept."""
    dims = {k: v for k, v in (dimensions or {}).items() if k in ALLOWED_DIMENSIONS}
    stamp = now_ms if now_ms is not None else int(time.time() * 1000)
    document: dict[str, Any] = {
        "_aws": {
            "Timestamp": stamp,
            "CloudWatchMetrics": [{
                "Namespace": METRIC_NAMESPACE,
                "Dimensions": [sorted(dims)],
                "Metrics": [{"Name": name, "Unit": unit}],
            }],
        },
        name: value,
    }
    document.update(dims)
    return json.dumps(document, sort_keys=True)


@contextmanager
def _attached(parent: Any | None) -> Iterator[None]:
    """Attach the parent OpenTelemetry context while the task runs, if OTel is installed."""
    if parent is None:
        yield
        return
    from opentelemetry import context as otel_context
    token = otel_context.attach(parent)
    try:
        yield
    finally:
        otel_context.detach(token)


class SQSWorkerLoop:
    def __init__(self, sqs_client: Any, queue_url: str, handler: Handler,
                 max_messages: int = MAX_BATCH, wait_seconds: int = 20, visibility_timeout: int = 60,
                 max_receive_count: int = 5, verifier: ContextVerifier | None = None,
                 emit: Callable[[str], None] = print) -> None:
        if not 1 <= max_messages <= MAX_BATCH:
            raise ValueError("max_messages must be between 1 and 10")
        self._sqs = sqs_client
        self._queue_url = queue_url
        self._handler = handler
        self._max_messages = max_messages
        self._wait = wait_seconds
        self._visibility = visibility_timeout
        self._max_receive = max_receive_count
        self._verifier = verifier
        self._emit = emit
        self._stop = threading.Event()

    def request_stop(self) -> None:
        self._stop.set()

    def run_once(self) -> int:
        response = self._sqs.receive_message(
            QueueUrl=self._queue_url,
            MaxNumberOfMessages=self._max_messages,
            WaitTimeSeconds=self._wait,
            MessageAttributeNames=["traceparent", "tracestate", "eaip-context"],
            AttributeNames=["ApproximateReceiveCount"],
        )
        messages = response.get("Messages", [])
        for message in messages:
            self._handle(message)
        return len(messages)

    def run_forever(self, max_iterations: int | None = None) -> None:
        iterations = 0
        while not self._stop.is_set():
            self.run_once()
            iterations += 1
            if max_iterations is not None and iterations >= max_iterations:
                break

    def _handle(self, message: Mapping[str, Any]) -> None:
        receipt = message["ReceiptHandle"]
        receive_count = int(message.get("Attributes", {}).get("ApproximateReceiveCount", "1"))
        if receive_count > self._max_receive:
            self._emit(emf_metric("PoisonRetained", 1, dimensions={"Component": "worker"}))
            return  # not deleted: the redrive policy moves it to the DLQ
        try:
            tenant_id, task_id = parse_pointer(message["Body"])
        except (InvalidEnvelope, ValueError, KeyError):
            self._emit(emf_metric("MalformedPointer", 1, dimensions={"Component": "worker"}))
            return
        if self._verifier is not None and not self._verify(message, tenant_id, task_id):
            self._emit(emf_metric("ContextRejected", 1, dimensions={"Component": "worker"}))
            return
        parent = trace_context.extract_parent(trace_context.from_message_attributes(message.get("MessageAttributes")))
        beat = lambda: self._sqs.change_message_visibility(  # noqa: E731
            QueueUrl=self._queue_url, ReceiptHandle=receipt, VisibilityTimeout=self._visibility)
        with periodic(beat, self._visibility / 3), _attached(parent):
            result = self._handler(tenant_id, task_id, parent)
        if result.ack:
            self._sqs.delete_message(QueueUrl=self._queue_url, ReceiptHandle=receipt)
        self._emit(emf_metric("TaskOutcome", 1, dimensions={"Outcome": result.outcome, "Component": "worker"}))

    def _verify(self, message: Mapping[str, Any], tenant_id: str, task_id: str) -> bool:
        attr = (message.get("MessageAttributes") or {}).get("eaip-context", {}).get("StringValue")
        if not attr:
            return False
        try:
            ctx = self._verifier.verify(json.loads(attr), expected_tenant=tenant_id)  # type: ignore[union-attr]
        except (ContextRejected, ValueError):
            return False
        return ctx.resource_id == task_id and ctx.action == "task.execute"


def build_worker_from_env(environ: Mapping[str, str], region: str) -> tuple[Handler, Any, str]:
    """Wire real AWS adapters from environment variables. Imports boto3 only here."""
    import boto3
    from aws_adapters import AWSExecutionRepository, BedrockConverseModel, OPAHTTPPolicy
    from durable_execution import TaskWorker

    repo = AWSExecutionRepository(boto3.client("dynamodb", region_name=region), environ["EAIP_TASK_TABLE"])
    worker = TaskWorker(repo, OPAHTTPPolicy(environ["EAIP_OPA_URL"]),
                        BedrockConverseModel(boto3.client("bedrock-runtime", region_name=region),
                                             environ["EAIP_BEDROCK_MODEL_ID"]))
    return (lambda tenant, task, _parent: worker.process(tenant, task)), boto3.client("sqs", region_name=region), environ["EAIP_TASK_QUEUE_URL"]


def main(argv: list[str] | None = None, environ: Mapping[str, str] | None = None) -> int:
    parser = argparse.ArgumentParser(description="EAIP SQS worker runtime (long polling).")
    parser.add_argument("--region", default=os.environ.get("AWS_REGION", "us-east-1"))
    parser.add_argument("--max-iterations", type=int, default=None,
                        help="stop after N receive cycles (default: run until SIGTERM)")
    parser.add_argument("--visibility-timeout", type=int, default=60)
    parser.add_argument("--max-receive-count", type=int, default=5)
    args = parser.parse_args(argv)
    env = os.environ if environ is None else environ

    handler, sqs, queue_url = build_worker_from_env(env, args.region)
    verifier = None
    settings = strict_mode_settings(env)
    if settings["required"]:
        import boto3
        keyring = {"current": KMSMacBackend(boto3.client("kms", region_name=args.region), settings["kms_key_id"])}
        verifier = ContextVerifier(keyring, issuer=settings["issuer"], audience=settings["audience"],
                                   replay_guard=DynamoDBReplayGuard(
                                       boto3.client("dynamodb", region_name=args.region),
                                       settings["replay_table"]))
    loop = SQSWorkerLoop(sqs, queue_url, handler, visibility_timeout=args.visibility_timeout,
                         max_receive_count=args.max_receive_count, verifier=verifier)
    for sig in (signal.SIGTERM, signal.SIGINT):
        signal.signal(sig, lambda *_: loop.request_stop())
    loop.run_forever(args.max_iterations)
    return 0


if __name__ == "__main__":
    sys.exit(main())
