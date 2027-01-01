"""Keyring, KMS signing, worker verification and publisher wiring. Fake clients only, no AWS calls."""
import hashlib
import hmac
import json
import types

import pytest

import worker_runtime
from aws_adapters import OPAHTTPPolicy, OutboxPublisher
from durable_execution import TaskEnvelope, pointer_body
from outbox_runner import main as outbox_main
from signed_execution_context import (
    ConfigError,
    ContextRejected,
    InMemoryReplayGuard,
    KMSContextSigner,
    KMSContextVerifier,
    KMSKeyRing,
    KMSKeyVersion,
    signer_from_env,
)
from worker_runtime import SQSWorkerLoop, durable_requester_lookup, main as worker_main

# Fixed fake key material, one per KMS key ID. Test-only.
KEYS = {
    "arn:kms:key/old": b"fake-old-key-0000000000000000000001",
    "arn:kms:key/new": b"fake-new-key-0000000000000000000002",
}
ISSUER = "https://issuer.test"


class ClientError(Exception):
    def __init__(self, code):
        super().__init__(code)
        self.response = {"Error": {"Code": code}}


class MultiKeyKMS:
    """Emulates GenerateMac / VerifyMac with one HMAC key per KeyId."""

    def __init__(self, keys=KEYS):
        self.keys = dict(keys)

    def _key(self, key_id):
        if key_id not in self.keys:
            raise ClientError("NotFoundException")
        return self.keys[key_id]

    def generate_mac(self, KeyId, Message, MacAlgorithm):
        return {"Mac": hmac.new(self._key(KeyId), Message, hashlib.sha256).digest()}

    def verify_mac(self, KeyId, Message, MacAlgorithm, Mac):
        expected = hmac.new(self._key(KeyId), Message, hashlib.sha256).digest()
        if not hmac.compare_digest(expected, Mac):
            raise ClientError("KMSInvalidMacException")
        return {"MacValid": True}


def keyring(active="v2", retired_listed=True):
    versions = [KMSKeyVersion("v2", "arn:kms:key/new")]
    if retired_listed:
        versions.append(KMSKeyVersion("v1", "arn:kms:key/old"))
    return KMSKeyRing(versions, active_version=active)


def signed(kms=None, ring=None, **overrides):
    values = dict(subject="user-1", tenant_id="tenant-a", action="task.execute",
                  resource_id="task-1", policy_revision="rev-7")
    values.update(overrides)
    signer = KMSContextSigner(kms or MultiKeyKMS(), ring or keyring(), issuer=ISSUER)
    return signer.sign(**values)


# ---- keyring, signer and verifier -------------------------------------------------------------

def test_signer_selects_the_active_key_version_and_verifier_accepts_allowlisted_versions():
    kms = MultiKeyKMS()
    envelope = signed(kms, keyring(active="v2"))
    assert envelope["kid"] == "v2"
    verifier = KMSContextVerifier(kms, keyring(active="v2"), issuer=ISSUER)
    assert verifier.verify(envelope, expected_tenant="tenant-a").subject == "user-1"


def test_in_flight_context_signed_with_the_retiring_key_verifies_during_the_overlap():
    kms = MultiKeyKMS()
    old_envelope = signed(kms, keyring(active="v1"))
    assert old_envelope["kid"] == "v1"
    overlap = KMSContextVerifier(kms, keyring(active="v2", retired_listed=True), issuer=ISSUER)
    assert overlap.verify(old_envelope).resource_id == "task-1"


def test_unknown_key_id_is_rejected_before_any_kms_call():
    kms = MultiKeyKMS()
    envelope = signed(kms, keyring(active="v2"))
    envelope["kid"] = "v9"
    verifier = KMSContextVerifier(kms, keyring(active="v2"), issuer=ISSUER)
    with pytest.raises(ContextRejected, match="unknown or retired key version"):
        verifier.verify(envelope)


def test_retired_key_is_rejected_once_removed_from_the_allowlist():
    kms = MultiKeyKMS()
    old_envelope = signed(kms, keyring(active="v1"))
    after_drain = KMSContextVerifier(kms, keyring(active="v2", retired_listed=False), issuer=ISSUER)
    with pytest.raises(ContextRejected, match="unknown or retired key version"):
        after_drain.verify(old_envelope)


def test_keyring_rejects_inconsistent_configuration():
    with pytest.raises(ValueError, match="active key version"):
        KMSKeyRing([KMSKeyVersion("v1", "arn:kms:key/old")], active_version="v3")
    with pytest.raises(ValueError, match="duplicate"):
        KMSKeyRing([KMSKeyVersion("v1", "a"), KMSKeyVersion("v1", "b")], active_version="v1")
    with pytest.raises(ValueError):
        KMSKeyVersion("bad version", "arn")
    with pytest.raises(ValueError):
        KMSKeyRing([], active_version="v1")


def test_tampered_kid_pointing_at_another_key_fails_the_mac_check():
    kms = MultiKeyKMS()
    envelope = signed(kms, keyring(active="v2"))
    envelope["kid"] = "v1"  # the old key cannot validate a MAC made by the new key
    verifier = KMSContextVerifier(kms, keyring(active="v2"), issuer=ISSUER)
    with pytest.raises(ContextRejected, match="signature mismatch"):
        verifier.verify(envelope)


def test_publisher_signer_is_built_only_when_configured_and_requires_issuer_and_revision():
    kms = MultiKeyKMS()
    assert signer_from_env({}, kms) is None
    with pytest.raises(ConfigError, match="EAIP_CONTEXT_ISSUER"):
        signer_from_env({"EAIP_CONTEXT_KMS_KEY_ID": "arn:kms:key/new", "EAIP_POLICY_REVISION": "rev-7"}, kms)
    signer = signer_from_env({"EAIP_CONTEXT_KMS_KEY_ID": "arn:kms:key/new", "EAIP_CONTEXT_ISSUER": ISSUER,
                              "EAIP_POLICY_REVISION": "rev-7"}, kms)
    assert signer.key_version == "v1"  # default version identifier for a single configured key


# ---- worker verification: rebinding, subject mismatch, redelivery, malformed input ------------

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


def message(body, envelope_text=None, receipt="rh-1"):
    attributes = {}
    if envelope_text is not None:
        attributes["eaip-context"] = {"DataType": "String", "StringValue": envelope_text}
    return {"MessageId": "m", "ReceiptHandle": receipt, "Body": body,
            "Attributes": {"ApproximateReceiveCount": "1"}, "MessageAttributes": attributes}


def run_worker(sqs, verifier, requester_of=None):
    calls = []

    def handler(tenant, task, parent):
        calls.append((tenant, task))
        return types.SimpleNamespace(outcome="SUCCEEDED", ack=True)

    loop = SQSWorkerLoop(sqs, "q", handler, verifier=verifier, requester_of=requester_of,
                         emit=lambda _: None)
    loop.run_once()
    return calls


def verifier_with(replay=None):
    return KMSContextVerifier(MultiKeyKMS(), keyring(active="v2"), issuer=ISSUER, replay_guard=replay)


def test_valid_signed_context_for_the_same_task_and_subject_reaches_the_handler():
    envelope = json.dumps(signed(), sort_keys=True)
    sqs = FakeSQS([message(pointer_body("tenant-a", "task-1"), envelope)])
    calls = run_worker(sqs, verifier_with(), requester_of=lambda t, k: "user-1")
    assert calls == [("tenant-a", "task-1")] and sqs.deleted == ["rh-1"]


def test_cross_task_rebinding_is_rejected_before_the_handler_runs():
    envelope = json.dumps(signed(resource_id="task-1"), sort_keys=True)
    sqs = FakeSQS([message(pointer_body("tenant-a", "task-2"), envelope)])
    calls = run_worker(sqs, verifier_with(), requester_of=lambda t, k: "user-1")
    assert calls == [] and sqs.deleted == []


def test_subject_that_differs_from_the_durable_requester_is_rejected():
    envelope = json.dumps(signed(subject="user-2"), sort_keys=True)
    sqs = FakeSQS([message(pointer_body("tenant-a", "task-1"), envelope)])
    calls = run_worker(sqs, verifier_with(), requester_of=lambda t, k: "user-1")
    assert calls == [] and sqs.deleted == []


def test_missing_durable_task_record_rejects_the_subject_check():
    envelope = json.dumps(signed(), sort_keys=True)
    sqs = FakeSQS([message(pointer_body("tenant-a", "task-1"), envelope)])
    calls = run_worker(sqs, verifier_with(), requester_of=lambda t, k: None)
    assert calls == [] and sqs.deleted == []


@pytest.mark.parametrize("attribute", [None, "", "not json", "[1, 2]", '{"kid": "v2"}', '"text"'])
def test_unsigned_or_malformed_envelopes_are_rejected_without_reading_tenant_data(attribute):
    sqs = FakeSQS([message(pointer_body("tenant-a", "task-1"), attribute)])
    lookups = []
    calls = run_worker(sqs, verifier_with(), requester_of=lambda t, k: lookups.append(k) or "user-1")
    assert calls == [] and sqs.deleted == [] and lookups == []


def test_redelivery_of_the_same_task_is_accepted_but_the_execution_id_stays_bound_to_that_task():
    replay = InMemoryReplayGuard()
    envelope = signed()
    verifier = KMSContextVerifier(MultiKeyKMS(), keyring(active="v2"), issuer=ISSUER, replay_guard=replay)
    first = run_worker(FakeSQS([message(pointer_body("tenant-a", "task-1"), json.dumps(envelope))]), verifier,
                       requester_of=lambda t, k: "user-1")
    redelivered = run_worker(FakeSQS([message(pointer_body("tenant-a", "task-1"), json.dumps(envelope))]),
                             verifier, requester_of=lambda t, k: "user-1")
    assert first == redelivered == [("tenant-a", "task-1")]
    # The execution ID is bound to task-1 at the replay guard, so it cannot be reused for task-2.
    ctx = verifier.verify(envelope)
    assert replay.consume(ctx.jti, "task-2", ctx.expires_at) is False


def test_durable_requester_lookup_reads_the_stored_envelope_only():
    class Repo:
        def get(self, tenant, task):
            return {"envelope": {"requester": "user-1"}} if task == "task-1" else None

    lookup = durable_requester_lookup(Repo())
    assert lookup("tenant-a", "task-1") == "user-1"
    assert lookup("tenant-a", "task-2") is None


# ---- strict mode refuses to start ------------------------------------------------------------

def test_strict_mode_with_a_missing_variable_refuses_to_start_before_any_aws_client(monkeypatch, capsys):
    def build_must_not_run(*_args, **_kwargs):
        raise AssertionError("worker must not build AWS clients when strict configuration is incomplete")

    monkeypatch.setattr(worker_runtime, "build_worker_from_env", build_must_not_run)
    env = {"EAIP_REQUIRE_SIGNED_CONTEXT": "true", "EAIP_CONTEXT_ISSUER": ISSUER,
           "EAIP_CONTEXT_REPLAY_TABLE": "replay"}
    assert worker_main(["--max-iterations", "1"], environ=env) == 2
    assert "EAIP_CONTEXT_KMS_KEY_ID" in capsys.readouterr().err


def test_strict_mode_with_every_variable_proceeds_to_build_the_worker(monkeypatch):
    seen = []

    def build(env, region):
        seen.append(region)
        raise KeyError("EAIP_TASK_TABLE")  # stands in for an incomplete worker configuration

    monkeypatch.setattr(worker_runtime, "build_worker_from_env", build)
    env = {"EAIP_REQUIRE_SIGNED_CONTEXT": "true", "EAIP_CONTEXT_KMS_KEY_ID": "arn:kms:key/new",
           "EAIP_CONTEXT_ISSUER": ISSUER, "EAIP_CONTEXT_REPLAY_TABLE": "replay"}
    with pytest.raises(KeyError):
        worker_main(["--max-iterations", "1", "--region", "us-east-1"], environ=env)
    assert seen == ["us-east-1"]


def test_publisher_refuses_to_start_when_signing_is_configured_without_a_task_table(capsys):
    env = {"EAIP_CONTEXT_KMS_KEY_ID": "arn:kms:key/new", "EAIP_CONTEXT_ISSUER": ISSUER,
           "EAIP_POLICY_REVISION": "rev-7"}
    assert outbox_main(["--outbox-table", "o", "--index-name", "i", "--queue-url", "q"], environ=env) == 2
    assert "--task-table" in capsys.readouterr().err


# ---- publisher attaches the signed token as an SQS message attribute --------------------------

class PublisherDynamo:
    def __init__(self, outbox_item, task_envelope=None):
        self.outbox_item = outbox_item
        self.task_envelope = task_envelope
        self.updates = []
        self.consistent_reads = []

    def query(self, **_):
        return {"Items": [self.outbox_item]}

    def get_item(self, **kwargs):
        self.consistent_reads.append(kwargs)
        if self.task_envelope is None:
            return {}
        return {"Item": {"tenant_id": {"S": "tenant-a"}, "task_id": {"S": "task-1"},
                         "envelope": {"M": {"requester": {"S": self.task_envelope}}}}}

    def update_item(self, **kwargs):
        self.updates.append(kwargs)
        return {}


class RecordingSQS:
    def __init__(self):
        self.sent = []

    def send_message(self, **kwargs):
        self.sent.append(kwargs)


OUTBOX_ITEM = {"tenant_id": {"S": "tenant-a"}, "event_id": {"S": "evt-1"}, "task_id": {"S": "task-1"},
               "publish_status": {"S": "PENDING"}}


def test_publisher_attaches_a_signed_context_that_the_worker_verifies():
    kms = MultiKeyKMS()
    signer = KMSContextSigner(kms, keyring(active="v2"), issuer=ISSUER)
    ddb, sqs = PublisherDynamo(OUTBOX_ITEM, task_envelope="user-1"), RecordingSQS()
    count = OutboxPublisher(ddb, sqs, "outbox", "idx", "q", context_signer=signer, task_table="tasks",
                            policy_revision="rev-7").publish_pending(max_pages=1)
    assert count == 1
    attribute = sqs.sent[0]["MessageAttributes"]["eaip-context"]
    assert attribute["DataType"] == "String"
    body = json.loads(sqs.sent[0]["MessageBody"])
    assert (body["tenant_id"], body["task_id"]) == ("tenant-a", "task-1")  # pointer only, no subject
    ctx = KMSContextVerifier(kms, keyring(active="v2"), issuer=ISSUER).verify(
        json.loads(attribute["StringValue"]), expected_tenant="tenant-a")
    assert (ctx.subject, ctx.resource_id, ctx.action, ctx.policy_revision) == (
        "user-1", "task-1", "task.execute", "rev-7")
    assert ddb.consistent_reads[0]["ConsistentRead"] is True
    assert ddb.updates[0]["ExpressionAttributeValues"][":published"] == {"S": "PUBLISHED"}


def test_publisher_does_not_send_or_mark_published_without_a_durable_requester():
    signer = KMSContextSigner(MultiKeyKMS(), keyring(active="v2"), issuer=ISSUER)
    ddb, sqs = PublisherDynamo(OUTBOX_ITEM, task_envelope=None), RecordingSQS()
    count = OutboxPublisher(ddb, sqs, "outbox", "idx", "q", context_signer=signer, task_table="tasks",
                            policy_revision="rev-7").publish_pending(max_pages=1)
    assert count == 0 and sqs.sent == [] and ddb.updates == []


def test_signed_publisher_requires_a_task_table_and_policy_revision():
    signer = KMSContextSigner(MultiKeyKMS(), keyring(active="v2"), issuer=ISSUER)
    with pytest.raises(ValueError, match="task_table"):
        OutboxPublisher(PublisherDynamo(OUTBOX_ITEM), RecordingSQS(), "o", "i", "q", context_signer=signer)


def test_unsigned_publisher_still_sends_pointer_only_messages():
    ddb, sqs = PublisherDynamo(OUTBOX_ITEM, task_envelope="user-1"), RecordingSQS()
    OutboxPublisher(ddb, sqs, "outbox", "idx", "q").publish_pending(max_pages=1)
    assert "MessageAttributes" not in sqs.sent[0]


# ---- OPA client request shape and decision_id placement ---------------------------------------

def opa_envelope():
    return TaskEnvelope(tenant_id="tenant-a", task_id="task-1", requester="user-1", intent="x", input={})


def test_opa_request_is_typed_and_carries_no_intent_or_task_input():
    captured = {}

    def post(url, body):
        captured["url"] = url
        captured["body"] = json.loads(body)
        return json.dumps({"result": {"allow": True, "decision_id": "dec-1"}}).encode()

    decision = OPAHTTPPolicy("https://opa.internal.example:8181", post=post).decide(opa_envelope())
    assert captured["url"].endswith("/v1/data/eaip/worker/allow")
    assert captured["body"] == {"input": {
        "principal": {"tenant_id": "tenant-a", "subject": "user-1"},
        "action": "tool:execute",
        "resource": {"tenant_id": "tenant-a", "requester": "user-1", "task_id": "task-1"},
    }}
    assert (decision.allowed, decision.decision_id) == (True, "dec-1")
