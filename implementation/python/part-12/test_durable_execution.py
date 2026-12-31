"""Tests for durable_execution, trace_context, worker_runtime and outbox_runner. Offline."""
import json
import time

import pytest

import trace_context
from durable_execution import (
    InMemoryTaskRepository,
    InvalidEnvelope,
    ModelResult,
    ModelTimeout,
    ModelTransient,
    PolicyDecision,
    PolicyMalformed,
    PolicyUnavailable,
    SQSTaskDispatcher,
    StaleLease,
    TaskEnvelope,
    TaskWorker,
    parse_pointer,
    periodic,
    pointer_body,
    request_digest,
)
from outbox_runner import run_cycles
import threading
from worker_runtime import SQSWorkerLoop, emf_metric

VALID_TRACEPARENT = "00-4bf92f3577b34da6a3ce929d0e0e4736-00f067aa0ba902b7-01"
T0 = 1000.0


def envelope(**overrides):
    values = dict(tenant_id="tenant-a", task_id="task-1", requester="user-1",
                  intent="summarize", input={"doc": "d1"})
    values.update(overrides)
    return TaskEnvelope(**values)


class FakePolicy:
    def __init__(self, decision=None, exc=None):
        self.decision = decision or PolicyDecision(allowed=True, decision_id="dec-1")
        self.exc = exc
        self.calls = 0

    def decide(self, env):
        self.calls += 1
        if self.exc:
            raise self.exc
        return self.decision


class FakeModel:
    def __init__(self, exc=None):
        self.exc = exc
        self.calls = 0

    def invoke(self, env):
        self.calls += 1
        if self.exc:
            raise self.exc
        return ModelResult(model_id="fixed-model", text="summary text")


def worker_with(policy=None, model=None, repo=None):
    repo = repo or InMemoryTaskRepository()
    worker = TaskWorker(repo, policy or FakePolicy(), model or FakeModel(), lease_seconds=30,
                        clock=lambda: T0)
    return repo, worker


def test_request_digest_is_canonical_and_ignores_key_order():
    assert request_digest("a", {"x": 1, "y": 2}, "u") == request_digest("a", {"y": 2, "x": 1}, "u")


def test_envelope_rejects_unknown_fields_and_invalid_traceparent():
    with pytest.raises(InvalidEnvelope):
        TaskEnvelope.from_dict({**envelope().to_dict(), "tenant_hint": "x"})
    with pytest.raises(InvalidEnvelope, match="traceparent"):
        envelope(traceparent="not-a-traceparent")


def test_pointer_message_carries_identifiers_only():
    body = pointer_body("tenant-a", "task-1")
    assert set(json.loads(body)) == {"schema", "tenant_id", "task_id"}
    assert parse_pointer(body) == ("tenant-a", "task-1")
    with pytest.raises(InvalidEnvelope):
        parse_pointer(json.dumps({"schema": "eaip.task-pointer.v1", "tenant_id": "t", "task_id": "x", "prompt": "p"}))


def test_successful_run_writes_receipt_last_with_policy_and_model_identifiers():
    repo, worker = worker_with()
    repo.create(envelope())
    result = worker.process("tenant-a", "task-1")
    assert (result.outcome, result.ack) == ("SUCCEEDED", True)
    assert result.receipt["model_id"] == "fixed-model"
    assert result.receipt["policy_decision_id"] == "dec-1"
    assert result.receipt["fence"] == 1 and result.receipt["attempt"] == 1
    assert repo.get("tenant-a", "task-1").status == "SUCCEEDED"


def test_policy_denial_is_terminal_acknowledged_and_never_reaches_the_model():
    model = FakeModel()
    repo, worker = worker_with(policy=FakePolicy(PolicyDecision(False, "dec-deny")), model=model)
    repo.create(envelope())
    result = worker.process("tenant-a", "task-1")
    assert (result.outcome, result.ack) == ("DENIED", True)
    assert model.calls == 0


def test_malformed_policy_output_fails_closed():
    model = FakeModel()
    repo, worker = worker_with(policy=FakePolicy(exc=PolicyMalformed("no decision_id")), model=model)
    repo.create(envelope())
    assert worker.process("tenant-a", "task-1").outcome == "DENIED"
    assert model.calls == 0


def test_policy_outage_is_retryable_and_not_acknowledged_then_redelivered():
    policy = FakePolicy(exc=PolicyUnavailable("opa down"))
    repo, worker = worker_with(policy=policy)
    repo.create(envelope())
    first = worker.process("tenant-a", "task-1")
    assert (first.outcome, first.ack) == ("RETRYABLE", False)
    policy.exc = None
    second = worker.process("tenant-a", "task-1")
    assert second.outcome == "SUCCEEDED"
    assert repo.get("tenant-a", "task-1").fence == 2  # a new claim increments the fence


def test_transient_model_error_is_retryable_not_acknowledged():
    repo, worker = worker_with(model=FakeModel(exc=ModelTransient("ThrottlingException")))
    repo.create(envelope())
    result = worker.process("tenant-a", "task-1")
    assert (result.outcome, result.ack) == ("RETRYABLE", False)


def test_ambiguous_model_timeout_needs_reconciliation_and_is_not_replayed():
    repo, worker = worker_with(model=FakeModel(exc=ModelTimeout("timeout")))
    repo.create(envelope())
    first = worker.process("tenant-a", "task-1")
    assert (first.outcome, first.ack) == ("NEEDS_RECONCILIATION", True)
    assert worker.process("tenant-a", "task-1").outcome == "NOT_CLAIMED"


def test_stale_worker_cannot_complete_after_a_newer_claim():
    repo = InMemoryTaskRepository()
    repo.create(envelope())
    first = repo.claim("tenant-a", "task-1", now=T0, lease_seconds=10)
    second = repo.claim("tenant-a", "task-1", now=T0 + 11, lease_seconds=10)
    assert (first.fence, second.fence) == (1, 2)
    with pytest.raises(StaleLease):
        repo.complete("tenant-a", "task-1", first.fence, "SUCCEEDED", now=T0 + 11)


def test_expired_lease_cannot_be_renewed():
    repo = InMemoryTaskRepository()
    repo.create(envelope())
    claimed = repo.claim("tenant-a", "task-1", now=T0, lease_seconds=10)
    assert repo.renew("tenant-a", "task-1", claimed.fence, now=T0 + 5, lease_seconds=10) is True
    assert repo.renew("tenant-a", "task-1", claimed.fence, now=T0 + 30, lease_seconds=10) is False


def test_tenant_scoped_read_hides_tasks_from_other_tenants():
    repo = InMemoryTaskRepository()
    repo.create(envelope())
    assert repo.get("tenant-b", "task-1") is None
    assert repo.get("tenant-a", "task-1") is not None


def test_fifo_dispatch_requires_explicit_group_and_standard_queue_sends_no_group_fields():
    with pytest.raises(ValueError):
        SQSTaskDispatcher(object(), "q", fifo=True)

    class SQS:
        def __init__(self):
            self.kwargs = None

        def send_message(self, **kwargs):
            self.kwargs = kwargs
            return {"MessageId": "m1"}

    sqs = SQS()
    assert SQSTaskDispatcher(sqs, "q").dispatch(envelope()) == "m1"
    assert "MessageGroupId" not in sqs.kwargs and "MessageDeduplicationId" not in sqs.kwargs
    assert "summarize" not in sqs.kwargs["MessageBody"]  # pointer only, no prompt content


def test_heartbeat_runs_while_block_is_active_and_stops_on_exit():
    calls = []
    with periodic(lambda: calls.append(1), 0.01):
        time.sleep(0.1)
    seen = len(calls)
    time.sleep(0.05)
    assert seen > 0 and len(calls) == seen


def test_trace_context_rejects_invalid_headers_and_keeps_valid_ones():
    assert trace_context.TraceContext.from_fields("00-" + "0" * 32 + "-00f067aa0ba902b7-01") is None
    assert trace_context.TraceContext.from_fields(VALID_TRACEPARENT, "vendor=abc") is not None
    assert trace_context.TraceContext.from_fields(VALID_TRACEPARENT, "BAD STATE").tracestate is None


def test_trace_context_round_trips_through_sqs_message_attributes():
    context = trace_context.TraceContext.from_fields(VALID_TRACEPARENT, "vendor=abc")
    attributes = trace_context.to_message_attributes(context)
    assert trace_context.from_message_attributes(attributes) == context


def test_persisted_trace_context_takes_precedence_over_publisher_local():
    persisted = trace_context.TraceContext.from_fields(VALID_TRACEPARENT)
    local = trace_context.TraceContext.from_fields("00-" + "a" * 32 + "-" + "b" * 16 + "-01")
    assert trace_context.choose_context(persisted, local) is persisted


def test_emf_metric_drops_identifiers_outside_the_dimension_allowlist():
    line = json.loads(emf_metric("TaskOutcome", 1, dimensions={"Outcome": "SUCCEEDED", "tenant_id": "tenant-a"}, now_ms=1))
    assert "tenant_id" not in line and line["Outcome"] == "SUCCEEDED"
    assert line["_aws"]["CloudWatchMetrics"][0]["Metrics"][0]["Name"] == "TaskOutcome"


class FakeSQS:
    def __init__(self, messages):
        self.messages = messages
        self.deleted = []
        self.received = 0

    def receive_message(self, **_):
        self.received += 1
        return {"Messages": self.messages if self.received == 1 else []}

    def delete_message(self, QueueUrl, ReceiptHandle):
        self.deleted.append(ReceiptHandle)

    def change_message_visibility(self, **_):
        return {}


def queue_message(body=None, count="1", attributes=None):
    return {"MessageId": "m", "ReceiptHandle": "rh-1", "Body": body or pointer_body("tenant-a", "task-1"),
            "Attributes": {"ApproximateReceiveCount": count}, "MessageAttributes": attributes or {}}


def test_worker_loop_deletes_acknowledged_messages_only():
    sqs = FakeSQS([queue_message()])
    loop = SQSWorkerLoop(sqs, "q", lambda t, k, p: type("R", (), {"outcome": "SUCCEEDED", "ack": True})(),
                         emit=lambda _: None)
    assert loop.run_once() == 1
    assert sqs.deleted == ["rh-1"]


def test_worker_loop_leaves_retryable_messages_for_redelivery():
    sqs = FakeSQS([queue_message()])
    loop = SQSWorkerLoop(sqs, "q", lambda t, k, p: type("R", (), {"outcome": "RETRYABLE", "ack": False})(),
                         emit=lambda _: None)
    loop.run_once()
    assert sqs.deleted == []


def test_poison_and_malformed_messages_are_retained_for_dlq_redrive():
    calls = []

    def handler(t, k, p):
        calls.append(k)
        return type("R", (), {"outcome": "SUCCEEDED", "ack": True})()

    poison = FakeSQS([queue_message(count="9")])
    SQSWorkerLoop(poison, "q", handler, max_receive_count=5, emit=lambda _: None).run_once()
    malformed = FakeSQS([queue_message(body='{"schema": "x"}')])
    SQSWorkerLoop(malformed, "q", handler, emit=lambda _: None).run_once()
    assert calls == [] and poison.deleted == [] and malformed.deleted == []


def test_worker_loop_refuses_messages_without_a_valid_signed_context():
    from signed_execution_context import ContextVerifier, LocalHMACBackend

    verifier = ContextVerifier({"k1": LocalHMACBackend(b"fake-test-key-000000000000000001")}, issuer="i")
    calls = []
    sqs = FakeSQS([queue_message()])
    loop = SQSWorkerLoop(sqs, "q", lambda t, k, p: calls.append(k), verifier=verifier, emit=lambda _: None)
    loop.run_once()
    assert calls == [] and sqs.deleted == []


def test_outbox_cycles_are_bounded_and_stop_early_on_shutdown():
    counts = []
    assert run_cycles(lambda: counts.append(1) or 2, cycles=3, interval=0, stop=threading.Event()) == 6
    assert len(counts) == 3
    stop = threading.Event()
    stop.set()
    assert run_cycles(lambda: 1, cycles=5, interval=0, stop=stop) == 0
