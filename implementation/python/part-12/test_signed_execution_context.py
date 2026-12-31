"""Tests for signed_execution_context. Offline: fake keys and fake KMS/DynamoDB clients only."""
import base64
import json

import pytest

from durable_execution import canonical_json
from signed_execution_context import (
    ConfigError,
    ContextRejected,
    ContextSigner,
    ContextVerifier,
    DynamoDBReplayGuard,
    InMemoryReplayGuard,
    KMSMacBackend,
    LocalHMACBackend,
    WeakKeyError,
    local_key_from_env,
    strict_mode_settings,
)

# Fixed fake keys, test-only. Never used outside this file.
FAKE_KEY = b"fake-test-key-000000000000000001"  # 32 bytes
OTHER_KEY = b"fake-other-key-11111111111111111"
ISSUER = "https://issuer.test"
NOW = 1_700_000_000


class Clock:
    def __init__(self, now):
        self.now = now

    def __call__(self):
        return self.now


def make_pair(clock=None, replay=None, ttl=60, max_ttl=300, issuer=ISSUER):
    clock = clock or Clock(NOW)
    signer = ContextSigner(LocalHMACBackend(FAKE_KEY), "k1", ISSUER, ttl_seconds=ttl, clock=clock)
    verifier = ContextVerifier({"k1": LocalHMACBackend(FAKE_KEY)}, issuer=issuer, replay_guard=replay,
                               max_ttl_seconds=max_ttl, clock=clock)
    return signer, verifier, clock


def sign_default(signer, **overrides):
    values = dict(subject="user-1", tenant_id="tenant-a", action="task.execute",
                  resource_id="task-1", policy_revision="rev-7")
    values.update(overrides)
    return signer.sign(**values)


def test_canonical_signing_is_independent_of_key_order():
    assert canonical_json({"b": 1, "a": {"y": 2, "x": 1}}) == canonical_json({"a": {"x": 1, "y": 2}, "b": 1})


def test_valid_context_verifies_and_carries_subject_tenant_and_policy_revision():
    signer, verifier, _ = make_pair()
    ctx = verifier.verify(sign_default(signer), expected_tenant="tenant-a")
    assert (ctx.subject, ctx.tenant_id, ctx.policy_revision) == ("user-1", "tenant-a", "rev-7")


def test_tampered_payload_is_rejected_as_signature_mismatch():
    signer, verifier, _ = make_pair()
    envelope = sign_default(signer)
    payload = json.loads(envelope["payload"])
    payload["subject"] = "attacker"
    envelope["payload"] = canonical_json(payload).decode("utf-8")
    with pytest.raises(ContextRejected, match="signature mismatch"):
        verifier.verify(envelope)


def test_issuer_mismatch_is_rejected():
    signer, _, clock = make_pair()
    other_verifier = ContextVerifier({"k1": LocalHMACBackend(FAKE_KEY)}, issuer="https://other.test", clock=clock)
    with pytest.raises(ContextRejected, match="issuer mismatch"):
        other_verifier.verify(sign_default(signer))


def test_audience_mismatch_is_rejected():
    signer, _, clock = make_pair()
    verifier = ContextVerifier({"k1": LocalHMACBackend(FAKE_KEY)}, issuer=ISSUER,
                               audience="eaip-reviewer", clock=clock)
    with pytest.raises(ContextRejected, match="audience mismatch"):
        verifier.verify(sign_default(signer))


def test_tenant_mismatch_is_rejected():
    signer, verifier, _ = make_pair()
    with pytest.raises(ContextRejected, match="tenant mismatch"):
        verifier.verify(sign_default(signer), expected_tenant="tenant-b")


def test_expired_context_is_rejected():
    clock = Clock(NOW)
    signer, verifier, clock = make_pair(clock=clock, ttl=60)
    envelope = sign_default(signer)
    clock.now = NOW + 61
    with pytest.raises(ContextRejected, match="expired"):
        verifier.verify(envelope)


def test_future_issue_time_is_rejected():
    signer_clock = Clock(NOW + 600)
    signer = ContextSigner(LocalHMACBackend(FAKE_KEY), "k1", ISSUER, clock=signer_clock)
    verifier = ContextVerifier({"k1": LocalHMACBackend(FAKE_KEY)}, issuer=ISSUER, clock=Clock(NOW))
    with pytest.raises(ContextRejected, match="issued in the future"):
        verifier.verify(sign_default(signer))


def test_single_use_replay_is_rejected():
    signer, verifier, _ = make_pair(replay=InMemoryReplayGuard(single_use=True))
    envelope = sign_default(signer)
    verifier.verify(envelope)
    with pytest.raises(ContextRejected, match="replayed"):
        verifier.verify(envelope)


def test_same_task_redelivery_is_accepted_until_expiry():
    signer, verifier, _ = make_pair(replay=InMemoryReplayGuard())
    envelope = sign_default(signer)
    verifier.verify(envelope)
    verifier.verify(envelope)  # at-least-once SQS redelivery must not be rejected


def test_execution_id_reused_for_a_different_task_is_denied():
    guard = InMemoryReplayGuard()
    assert guard.consume("jti-1", "task-1", NOW + 60) is True
    assert guard.consume("jti-1", "task-2", NOW + 60) is False


def test_weak_hmac_key_is_rejected():
    with pytest.raises(WeakKeyError):
        LocalHMACBackend(b"short")


def test_overlong_ttl_is_refused_when_signing():
    with pytest.raises(ValueError):
        ContextSigner(LocalHMACBackend(FAKE_KEY), "k1", ISSUER, ttl_seconds=301)


def test_overlong_lifetime_is_rejected_when_verifying():
    signer, _, clock = make_pair(ttl=120)
    verifier = ContextVerifier({"k1": LocalHMACBackend(FAKE_KEY)}, issuer=ISSUER, max_ttl_seconds=60, clock=clock)
    with pytest.raises(ContextRejected, match="lifetime out of bounds"):
        verifier.verify(sign_default(signer))


def test_unknown_or_retired_key_version_fails_closed():
    signer, verifier, _ = make_pair()
    envelope = sign_default(signer)
    envelope["kid"] = "retired"
    with pytest.raises(ContextRejected, match="unknown or retired key version"):
        verifier.verify(envelope)


def test_malformed_envelope_is_rejected_before_any_claim_is_read():
    _, verifier, _ = make_pair()
    with pytest.raises(ContextRejected, match="malformed envelope"):
        verifier.verify({"kid": "k1", "payload": "{}"})


def test_wrong_key_material_fails_signature_check():
    signer, _, clock = make_pair()
    verifier = ContextVerifier({"k1": LocalHMACBackend(OTHER_KEY)}, issuer=ISSUER, clock=clock)
    with pytest.raises(ContextRejected, match="signature mismatch"):
        verifier.verify(sign_default(signer))


class FakeKMS:
    """Emulates GenerateMac / VerifyMac with a fixed fake key."""

    class KMSInvalidMacException(Exception):
        pass

    def __init__(self, fail_verify=False):
        self.fail_verify = fail_verify
        self.calls = []

    def generate_mac(self, KeyId, Message, MacAlgorithm):
        self.calls.append(("generate", KeyId, MacAlgorithm))
        return {"Mac": LocalHMACBackend(FAKE_KEY).mac(Message)}

    def verify_mac(self, KeyId, Message, MacAlgorithm, Mac):
        self.calls.append(("verify", KeyId, MacAlgorithm))
        if self.fail_verify:
            raise RuntimeError("KMS unreachable")
        if Mac != LocalHMACBackend(FAKE_KEY).mac(Message):
            raise self.KMSInvalidMacException("bad mac")
        return {"MacValid": True}


def test_kms_backend_signs_and_verifies_through_injected_client():
    kms = FakeKMS()
    clock = Clock(NOW)
    signer = ContextSigner(KMSMacBackend(kms, "alias/eaip-context"), "v2", ISSUER, clock=clock)
    verifier = ContextVerifier({"v2": KMSMacBackend(kms, "alias/eaip-context")}, issuer=ISSUER, clock=clock)
    ctx = verifier.verify(sign_default(signer))
    assert ctx.jti and ("generate", "alias/eaip-context", "HMAC_SHA_256") in kms.calls


def test_kms_invalid_mac_is_a_rejection_but_kms_outage_fails_closed():
    kms = FakeKMS()
    clock = Clock(NOW)
    signer = ContextSigner(LocalHMACBackend(FAKE_KEY), "v2", ISSUER, clock=clock)
    envelope = sign_default(signer)
    envelope["mac"] = base64.b64encode(b"\x00" * 32).decode("ascii")
    verifier = ContextVerifier({"v2": KMSMacBackend(kms, "alias/eaip-context")}, issuer=ISSUER, clock=clock)
    with pytest.raises(ContextRejected, match="signature mismatch"):
        verifier.verify(envelope)
    outage = ContextVerifier({"v2": KMSMacBackend(FakeKMS(fail_verify=True), "alias/x")}, issuer=ISSUER, clock=clock)
    with pytest.raises(RuntimeError, match="KMS unreachable"):
        outage.verify(sign_default(signer))


class FakeDynamo:
    """Emulates a conditional PutItem: attribute_not_exist, or same resource_id."""

    class ConditionalCheckFailedException(Exception):
        response = {"Error": {"Code": "ConditionalCheckFailedException"}}

    def __init__(self):
        self.items = {}

    def put_item(self, TableName, Item, ConditionExpression, ExpressionAttributeValues=None):
        jti = Item["execution_id"]["S"]
        existing = self.items.get(jti)
        if existing is not None:
            same = ExpressionAttributeValues and existing["resource_id"]["S"] == ExpressionAttributeValues[":resource"]["S"]
            if not same:
                raise self.ConditionalCheckFailedException("exists")
            return {}
        self.items[jti] = Item
        return {}


def test_dynamodb_replay_guard_binds_execution_id_with_conditional_put():
    table = FakeDynamo()
    guard = DynamoDBReplayGuard(table, "eaip-context-replay")
    assert guard.consume("jti-9", "task-1", NOW + 60) is True
    assert guard.consume("jti-9", "task-1", NOW + 60) is True    # redelivery for the same task
    assert guard.consume("jti-9", "task-2", NOW + 60) is False   # rebinding to another task


def test_strict_mode_is_off_by_default_and_refuses_incomplete_configuration():
    assert strict_mode_settings({}) == {"required": False}
    with pytest.raises(ConfigError, match="EAIP_CONTEXT_KMS_KEY_ID"):
        strict_mode_settings({"EAIP_REQUIRE_SIGNED_CONTEXT": "true", "EAIP_CONTEXT_ISSUER": "i"})


def test_strict_mode_uses_worker_audience_by_default():
    settings = strict_mode_settings({
        "EAIP_REQUIRE_SIGNED_CONTEXT": "true", "EAIP_CONTEXT_KMS_KEY_ID": "alias/k",
        "EAIP_CONTEXT_REPLAY_TABLE": "replay", "EAIP_CONTEXT_ISSUER": "issuer"})
    assert settings["audience"] == "eaip-worker"


def test_local_key_is_read_from_environment_never_from_code():
    assert local_key_from_env({"EAIP_CONTEXT_HMAC_KEY": base64.b64encode(FAKE_KEY).decode()}) == FAKE_KEY
    with pytest.raises(ConfigError):
        local_key_from_env({})
