"""Durable task acceptance and worker execution, dependency-injected.

Per task the worker runs: policy decision first, model invocation second,
receipt write last. Policy denial or malformed policy output fails closed.
The in-memory repository implements the same protocol as the AWS repository
in aws_adapters.py and runs the local worker tests without AWS credentials.
"""
from __future__ import annotations

import copy
import hashlib
import json
import re
import threading
import time
from contextlib import contextmanager
from dataclasses import asdict, dataclass, field, replace
from typing import Any, Callable, Iterator, Mapping, Protocol

ENVELOPE_VERSION = 1
POINTER_SCHEMA = "eaip.task-pointer.v1"
_TRACEPARENT_RE = re.compile(r"^00-[0-9a-f]{32}-[0-9a-f]{16}-[0-9a-f]{2}$")

COMPLETION_OUTCOMES = {"SUCCEEDED", "DENIED", "FAILED", "NEEDS_RECONCILIATION", "RETRYABLE"}
# Outcomes acknowledged to SQS. RETRYABLE is never acknowledged so the message is redelivered.
ACKED_OUTCOMES = {"SUCCEEDED", "DENIED", "FAILED", "NEEDS_RECONCILIATION"}


class InvalidEnvelope(ValueError):
    """The task envelope failed validation."""


class PolicyUnavailable(Exception):
    """Transient policy-service outage. The task is retried later."""


class PolicyMalformed(Exception):
    """Policy output could not be interpreted. The worker fails closed."""


class ModelTransient(Exception):
    """Throttling, service unavailable or internal model error. Retry."""


class ModelTimeout(Exception):
    """Ambiguous upstream timeout. Reconcile before any replay."""


class StaleLease(Exception):
    """This worker no longer holds the task lease or fence."""


def canonical_json(value: Any) -> bytes:
    """Compact, sorted-key UTF-8 JSON. Go and Python must hash identical bytes."""
    return json.dumps(
        value, sort_keys=True, separators=(",", ":"), ensure_ascii=False, allow_nan=False
    ).encode("utf-8")


def request_digest(intent: str, task_input: Mapping[str, Any], requester: str) -> str:
    """SHA-256 over exactly intent, input and requester."""
    body = {"intent": intent, "input": task_input, "requester": requester}
    return hashlib.sha256(canonical_json(body)).hexdigest()


@dataclass(frozen=True)
class TaskEnvelope:
    tenant_id: str
    task_id: str
    requester: str
    intent: str
    input: dict[str, Any]
    traceparent: str | None = None
    tracestate: str | None = None
    schema_version: int = ENVELOPE_VERSION

    def __post_init__(self) -> None:
        for name in ("tenant_id", "task_id", "requester", "intent"):
            value = getattr(self, name)
            if not isinstance(value, str) or not value.strip():
                raise InvalidEnvelope(f"{name} is required")
        if not isinstance(self.input, dict):
            raise InvalidEnvelope("input must be an object")
        if self.schema_version != ENVELOPE_VERSION:
            raise InvalidEnvelope("unsupported envelope version")
        if self.traceparent is not None and not _TRACEPARENT_RE.match(self.traceparent):
            raise InvalidEnvelope("traceparent is not valid W3C syntax")
        if self.tracestate is not None and len(self.tracestate) > 512:
            raise InvalidEnvelope("tracestate is too long")

    def digest(self) -> str:
        return request_digest(self.intent, self.input, self.requester)

    def to_dict(self) -> dict[str, Any]:
        return asdict(self)

    @classmethod
    def from_dict(cls, data: Mapping[str, Any]) -> "TaskEnvelope":
        allowed = set(cls.__dataclass_fields__)
        unknown = set(data) - allowed
        if unknown:
            raise InvalidEnvelope(f"unknown envelope fields: {sorted(unknown)}")
        return cls(**dict(data))


def pointer_body(tenant_id: str, task_id: str) -> str:
    """Pointer-only SQS body. Prompts and documents never enter the queue."""
    return json.dumps(
        {"schema": POINTER_SCHEMA, "tenant_id": tenant_id, "task_id": task_id},
        sort_keys=True,
        separators=(",", ":"),
    )


def parse_pointer(body: str) -> tuple[str, str]:
    """Strictly parse a pointer message. Returns (tenant_id, task_id)."""
    data = json.loads(body)
    if not isinstance(data, dict) or set(data) != {"schema", "tenant_id", "task_id"}:
        raise InvalidEnvelope("pointer has unexpected shape")
    if data["schema"] != POINTER_SCHEMA:
        raise InvalidEnvelope("unknown pointer schema")
    if not all(isinstance(data[k], str) and data[k] for k in ("tenant_id", "task_id")):
        raise InvalidEnvelope("pointer identifiers must be non-empty strings")
    return data["tenant_id"], data["task_id"]


@dataclass
class TaskRecord:
    tenant_id: str
    task_id: str
    envelope: dict[str, Any]
    status: str = "PENDING"
    fence: int = 0
    attempt: int = 0
    lease_expires_at: float = 0.0
    receipt: dict[str, Any] | None = None


class TaskRepository(Protocol):
    def claim(self, tenant_id: str, task_id: str, now: float, lease_seconds: float) -> TaskRecord | None: ...
    def renew(self, tenant_id: str, task_id: str, fence: int, now: float, lease_seconds: float) -> bool: ...
    def complete(self, tenant_id: str, task_id: str, fence: int, outcome: str, now: float,
                 receipt: dict[str, Any] | None = None) -> None: ...


class InMemoryTaskRepository:
    """Concurrency-safe local repository with leases, fencing and terminal states."""

    def __init__(self) -> None:
        self._lock = threading.Lock()
        self._tasks: dict[tuple[str, str], TaskRecord] = {}

    def create(self, envelope: TaskEnvelope) -> TaskRecord:
        key = (envelope.tenant_id, envelope.task_id)
        with self._lock:
            if key in self._tasks:
                raise ValueError("task already exists")
            record = TaskRecord(envelope.tenant_id, envelope.task_id, envelope.to_dict())
            self._tasks[key] = record
            return copy.deepcopy(record)

    def get(self, tenant_id: str, task_id: str) -> TaskRecord | None:
        """Tenant-scoped read: a task under another tenant is simply not found."""
        with self._lock:
            record = self._tasks.get((tenant_id, task_id))
            return copy.deepcopy(record) if record else None

    def claim(self, tenant_id: str, task_id: str, now: float, lease_seconds: float) -> TaskRecord | None:
        with self._lock:
            record = self._tasks.get((tenant_id, task_id))
            if record is None:
                return None
            claimable = record.status in ("PENDING", "RETRYABLE") or (
                record.status == "RUNNING" and record.lease_expires_at <= now
            )
            if not claimable:
                return None
            record.status = "RUNNING"
            record.fence += 1
            record.attempt += 1
            record.lease_expires_at = now + lease_seconds
            return copy.deepcopy(record)

    def renew(self, tenant_id: str, task_id: str, fence: int, now: float, lease_seconds: float) -> bool:
        with self._lock:
            record = self._tasks.get((tenant_id, task_id))
            if record is None or record.status != "RUNNING" or record.fence != fence:
                return False
            if record.lease_expires_at <= now:
                return False
            record.lease_expires_at = now + lease_seconds
            return True

    def complete(self, tenant_id: str, task_id: str, fence: int, outcome: str, now: float,
                 receipt: dict[str, Any] | None = None) -> None:
        if outcome not in COMPLETION_OUTCOMES:
            raise ValueError(f"unknown outcome {outcome}")
        with self._lock:
            record = self._tasks.get((tenant_id, task_id))
            if record is None or record.status != "RUNNING" or record.fence != fence:
                raise StaleLease("fence does not match the current claim")
            if record.lease_expires_at <= now:
                raise StaleLease("lease expired before completion")
            record.status = outcome
            record.lease_expires_at = 0.0
            record.receipt = copy.deepcopy(receipt)


@dataclass(frozen=True)
class PolicyDecision:
    allowed: bool
    decision_id: str


@dataclass(frozen=True)
class ModelResult:
    model_id: str
    text: str


@dataclass(frozen=True)
class WorkerResult:
    outcome: str
    ack: bool
    receipt: dict[str, Any] | None = None


class PolicyPort(Protocol):
    def decide(self, envelope: TaskEnvelope) -> PolicyDecision: ...


class ModelPort(Protocol):
    def invoke(self, envelope: TaskEnvelope) -> ModelResult: ...


@contextmanager
def periodic(action: Callable[[], Any], interval: float) -> Iterator[None]:
    """Run action every interval seconds until the block exits.

    If action raises, the heartbeat stops; the worker detects the lost lease
    when it tries to complete the task.
    """
    stop = threading.Event()

    def run() -> None:
        while not stop.wait(interval):
            try:
                action()
            except Exception:  # noqa: BLE001 - stop renewing; completion will fail the fence check
                return

    thread = threading.Thread(target=run, daemon=True)
    thread.start()
    try:
        yield
    finally:
        stop.set()
        thread.join(timeout=interval + 1)


def build_receipt(envelope: TaskEnvelope, attempt: int, fence: int, outcome: str,
                  result_text: str, model_id: str, decision_id: str) -> dict[str, Any]:
    """Receipt with identifiers and a digest. The digest is not the protected result."""
    return {
        "tenant_id": envelope.tenant_id,
        "task_id": envelope.task_id,
        "attempt": attempt,
        "fence": fence,
        "outcome": outcome,
        "result_digest": hashlib.sha256(result_text.encode("utf-8")).hexdigest(),
        "model_id": model_id,
        "policy_decision_id": decision_id,
        "schema_version": ENVELOPE_VERSION,
    }


class TaskWorker:
    """Executes one claimed task: policy, then model, then receipt."""

    def __init__(self, repository: TaskRepository, policy: PolicyPort, model: ModelPort,
                 lease_seconds: float = 30.0, clock: Callable[[], float] = time.time) -> None:
        self._repo = repository
        self._policy = policy
        self._model = model
        self._lease_seconds = lease_seconds
        self._clock = clock

    def process(self, tenant_id: str, task_id: str) -> WorkerResult:
        claimed = self._repo.claim(tenant_id, task_id, self._clock(), self._lease_seconds)
        if claimed is None:
            return WorkerResult(outcome="NOT_CLAIMED", ack=False)
        try:
            beat = lambda: self._renew(tenant_id, task_id, claimed.fence)  # noqa: E731
            with periodic(beat, self._lease_seconds / 3):
                return self._execute(claimed)
        except StaleLease:
            return WorkerResult(outcome="STALE", ack=False)

    def _renew(self, tenant_id: str, task_id: str, fence: int) -> None:
        if not self._repo.renew(tenant_id, task_id, fence, self._clock(), self._lease_seconds):
            raise StaleLease("lease lost during heartbeat")

    def _execute(self, claimed: TaskRecord) -> WorkerResult:
        envelope = TaskEnvelope.from_dict(claimed.envelope)
        try:
            decision = self._policy.decide(envelope)
        except PolicyUnavailable:
            return self._finish(claimed, "RETRYABLE")
        except PolicyMalformed:
            return self._finish(claimed, "DENIED")  # fail closed
        if not isinstance(decision, PolicyDecision) or not decision.allowed:
            return self._finish(claimed, "DENIED")
        try:
            result = self._model.invoke(envelope)
        except ModelTransient:
            return self._finish(claimed, "RETRYABLE")
        except ModelTimeout:
            return self._finish(claimed, "NEEDS_RECONCILIATION")
        receipt = build_receipt(envelope, claimed.attempt, claimed.fence, "SUCCEEDED",
                                result.text, result.model_id, decision.decision_id)
        return self._finish(claimed, "SUCCEEDED", receipt=receipt)

    def _finish(self, claimed: TaskRecord, outcome: str,
                receipt: dict[str, Any] | None = None) -> WorkerResult:
        self._repo.complete(claimed.tenant_id, claimed.task_id, claimed.fence, outcome,
                            self._clock(), receipt)
        return WorkerResult(outcome=outcome, ack=outcome in ACKED_OUTCOMES, receipt=receipt)


class SQSTaskDispatcher:
    """Sends pointer messages. FIFO fields are used only when FIFO is explicit."""

    def __init__(self, sqs_client: Any, queue_url: str, fifo: bool = False,
                 message_group_id: str | None = None) -> None:
        if fifo and not message_group_id:
            raise ValueError("FIFO dispatch requires an explicit message_group_id")
        self._sqs = sqs_client
        self._queue_url = queue_url
        self._fifo = fifo
        self._group = message_group_id

    def dispatch(self, envelope: TaskEnvelope) -> str:
        kwargs: dict[str, Any] = {
            "QueueUrl": self._queue_url,
            "MessageBody": pointer_body(envelope.tenant_id, envelope.task_id),
        }
        if self._fifo:
            kwargs["MessageGroupId"] = self._group
            kwargs["MessageDeduplicationId"] = envelope.task_id
        response = self._sqs.send_message(**kwargs)
        return str(response.get("MessageId", ""))
