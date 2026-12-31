"""Authenticated execution context for asynchronous (SQS) boundaries.

The API builds a minimal context from the verified principal; the worker
authenticates it before using subject, tenant, action or resource. A valid
signature proves integrity and origin only. It never replaces the current
OPA authorization decision.

Keys come from environment variables (local HMAC) or from a KMS-style
backend (GenerateMac / VerifyMac). Tests use fixed fake keys in the test file.
"""
from __future__ import annotations

import base64
import binascii
import hashlib
import hmac
import json
import os
import secrets
import threading
import time
from dataclasses import asdict, dataclass, fields
from typing import Any, Callable, Mapping, Protocol

from durable_execution import canonical_json

DEFAULT_AUDIENCE = "eaip-worker"
MIN_KEY_BYTES = 32
MAX_TTL_SECONDS = 300
CLOCK_SKEW_SECONDS = 30


class ContextRejected(Exception):
    """The execution context failed verification. The reason is safe to log."""

    def __init__(self, reason: str) -> None:
        super().__init__(reason)
        self.reason = reason


class ConfigError(RuntimeError):
    """Strict-mode configuration is incomplete."""


class WeakKeyError(ValueError):
    """The HMAC key is shorter than the minimum."""


@dataclass(frozen=True)
class ExecutionContext:
    issuer: str
    audience: str
    subject: str
    tenant_id: str
    action: str
    resource_id: str
    policy_revision: str
    issued_at: int
    expires_at: int
    jti: str

    def to_payload(self) -> dict[str, Any]:
        return asdict(self)

    @classmethod
    def from_payload(cls, payload: Any) -> "ExecutionContext":
        if not isinstance(payload, dict) or set(payload) != {f.name for f in fields(cls)}:
            raise ContextRejected("malformed payload")
        for f in fields(cls):
            value = payload[f.name]
            if f.name in ("issued_at", "expires_at"):
                if not isinstance(value, int) or isinstance(value, bool):
                    raise ContextRejected("malformed payload")
            elif not isinstance(value, str) or not value:
                raise ContextRejected("malformed payload")
        return cls(**payload)


class MacBackend(Protocol):
    def mac(self, message: bytes) -> bytes: ...
    def verify(self, message: bytes, mac: bytes) -> bool: ...


class LocalHMACBackend:
    """HMAC-SHA-256 with a key supplied by the caller (environment or secret store)."""

    def __init__(self, key: bytes) -> None:
        if len(key) < MIN_KEY_BYTES:
            raise WeakKeyError(f"HMAC key must be at least {MIN_KEY_BYTES} bytes")
        self._key = key

    def mac(self, message: bytes) -> bytes:
        return hmac.new(self._key, message, hashlib.sha256).digest()

    def verify(self, message: bytes, mac: bytes) -> bool:
        return hmac.compare_digest(self.mac(message), mac)


def _error_code(exc: Exception) -> str:
    response = getattr(exc, "response", None) or {}
    return str(response.get("Error", {}).get("Code", "")) or type(exc).__name__


class KMSMacBackend:
    """GenerateMac / VerifyMac with a dedicated HMAC_SHA_256 KMS key. Client is injected.

    KMS Message is limited to 4096 bytes; canonical contexts are far smaller.
    """

    def __init__(self, kms_client: Any, key_id: str) -> None:
        self._kms = kms_client
        self._key_id = key_id

    def mac(self, message: bytes) -> bytes:
        response = self._kms.generate_mac(KeyId=self._key_id, Message=message, MacAlgorithm="HMAC_SHA_256")
        return bytes(response["Mac"])

    def verify(self, message: bytes, mac: bytes) -> bool:
        try:
            response = self._kms.verify_mac(KeyId=self._key_id, Message=message,
                                            MacAlgorithm="HMAC_SHA_256", Mac=mac)
        except Exception as exc:  # noqa: BLE001 - only an invalid MAC maps to False
            if _error_code(exc) == "KMSInvalidMacException":
                return False
            raise  # KMS outage: fail closed by propagating
        return bool(response.get("MacValid"))


class ContextSigner:
    def __init__(self, backend: MacBackend, key_version: str, issuer: str,
                 audience: str = DEFAULT_AUDIENCE, ttl_seconds: int = 60,
                 clock: Callable[[], float] = time.time) -> None:
        if not 0 < ttl_seconds <= MAX_TTL_SECONDS:
            raise ValueError(f"ttl must be between 1 and {MAX_TTL_SECONDS} seconds")
        self._backend = backend
        self._kid = key_version
        self._issuer = issuer
        self._audience = audience
        self._ttl = ttl_seconds
        self._clock = clock

    def sign(self, *, subject: str, tenant_id: str, action: str, resource_id: str,
             policy_revision: str) -> dict[str, str]:
        now = int(self._clock())
        context = ExecutionContext(
            issuer=self._issuer, audience=self._audience, subject=subject,
            tenant_id=tenant_id, action=action, resource_id=resource_id,
            policy_revision=policy_revision, issued_at=now, expires_at=now + self._ttl,
            jti=secrets.token_hex(16),
        )
        payload = canonical_json(context.to_payload())
        return {
            "kid": self._kid,
            "payload": payload.decode("utf-8"),
            "mac": base64.b64encode(self._backend.mac(payload)).decode("ascii"),
        }


class InMemoryReplayGuard:
    """Process-local binding of execution IDs. Tests only: replicas need a shared store."""

    def __init__(self, single_use: bool = False) -> None:
        self._single_use = single_use
        self._lock = threading.Lock()
        self._bindings: dict[str, tuple[str, int]] = {}

    def consume(self, jti: str, resource_id: str, expires_at: int) -> bool:
        with self._lock:
            bound = self._bindings.get(jti)
            if bound is None:
                self._bindings[jti] = (resource_id, expires_at)
                return True
            if self._single_use:
                return False
            return bound[0] == resource_id


class DynamoDBReplayGuard:
    """Atomic conditional PutItem binds jti to a task. TTL is cleanup only, not the security check."""

    def __init__(self, dynamodb_client: Any, table_name: str, single_use: bool = False) -> None:
        self._ddb = dynamodb_client
        self._table = table_name
        self._single_use = single_use

    def consume(self, jti: str, resource_id: str, expires_at: int) -> bool:
        kwargs: dict[str, Any] = {
            "TableName": self._table,
            "Item": {
                "execution_id": {"S": jti},
                "resource_id": {"S": resource_id},
                "ttl": {"N": str(int(expires_at))},
            },
        }
        if self._single_use:
            kwargs["ConditionExpression"] = "attribute_not_exist(execution_id)"
        else:
            kwargs["ConditionExpression"] = "attribute_not_exist(execution_id) OR resource_id = :resource"
            kwargs["ExpressionAttributeValues"] = {":resource": {"S": resource_id}}
        try:
            self._ddb.put_item(**kwargs)
        except Exception as exc:  # noqa: BLE001
            if _error_code(exc) == "ConditionalCheckFailedException":
                return False
            raise  # DynamoDB outage: fail closed
        return True


class ContextVerifier:
    def __init__(self, keyring: Mapping[str, MacBackend], issuer: str,
                 audience: str = DEFAULT_AUDIENCE, replay_guard: Any | None = None,
                 max_ttl_seconds: int = MAX_TTL_SECONDS,
                 clock: Callable[[], float] = time.time) -> None:
        self._keyring = dict(keyring)
        self._issuer = issuer
        self._audience = audience
        self._replay = replay_guard
        self._max_ttl = max_ttl_seconds
        self._clock = clock

    def verify(self, envelope: Mapping[str, Any], *, expected_tenant: str | None = None) -> ExecutionContext:
        kid = envelope.get("kid")
        payload_text = envelope.get("payload")
        mac_text = envelope.get("mac")
        if not all(isinstance(v, str) for v in (kid, payload_text, mac_text)):
            raise ContextRejected("malformed envelope")
        backend = self._keyring.get(kid)
        if backend is None:
            raise ContextRejected("unknown or retired key version")
        try:
            mac = base64.b64decode(mac_text, validate=True)
        except (binascii.Error, ValueError) as exc:
            raise ContextRejected("malformed mac") from exc
        payload = payload_text.encode("utf-8")
        if not backend.verify(payload, mac):
            raise ContextRejected("signature mismatch")
        try:
            context = ExecutionContext.from_payload(json.loads(payload_text))
        except json.JSONDecodeError as exc:
            raise ContextRejected("malformed payload") from exc
        self._check_claims(context, expected_tenant)
        if self._replay is not None and not self._replay.consume(context.jti, context.resource_id,
                                                                 context.expires_at):
            raise ContextRejected("replayed execution identifier")
        return context

    def _check_claims(self, ctx: ExecutionContext, expected_tenant: str | None) -> None:
        if ctx.issuer != self._issuer:
            raise ContextRejected("issuer mismatch")
        if ctx.audience != self._audience:
            raise ContextRejected("audience mismatch")
        if expected_tenant is not None and ctx.tenant_id != expected_tenant:
            raise ContextRejected("tenant mismatch")
        now = self._clock()
        if ctx.issued_at > now + CLOCK_SKEW_SECONDS:
            raise ContextRejected("issued in the future")
        if now >= ctx.expires_at:
            raise ContextRejected("expired")
        lifetime = ctx.expires_at - ctx.issued_at
        if lifetime <= 0 or lifetime > self._max_ttl:
            raise ContextRejected("lifetime out of bounds")


def strict_mode_settings(environ: Mapping[str, str] | None = None) -> dict[str, Any]:
    """Read EAIP_REQUIRE_SIGNED_CONTEXT and its required companions. Fails if incomplete."""
    env = os.environ if environ is None else environ
    if env.get("EAIP_REQUIRE_SIGNED_CONTEXT", "").lower() != "true":
        return {"required": False}
    missing = [n for n in ("EAIP_CONTEXT_KMS_KEY_ID", "EAIP_CONTEXT_REPLAY_TABLE", "EAIP_CONTEXT_ISSUER")
               if not env.get(n)]
    if missing:
        raise ConfigError(f"strict signed-context mode requires {', '.join(missing)}")
    return {
        "required": True,
        "kms_key_id": env["EAIP_CONTEXT_KMS_KEY_ID"],
        "replay_table": env["EAIP_CONTEXT_REPLAY_TABLE"],
        "issuer": env["EAIP_CONTEXT_ISSUER"],
        "audience": env.get("EAIP_CONTEXT_AUDIENCE", DEFAULT_AUDIENCE),
    }


def local_key_from_env(environ: Mapping[str, str] | None = None,
                       name: str = "EAIP_CONTEXT_HMAC_KEY") -> bytes:
    """Load a base64-encoded local HMAC key from the environment. Never stored in code."""
    env = os.environ if environ is None else environ
    value = env.get(name)
    if not value:
        raise ConfigError(f"{name} is not set")
    try:
        return base64.b64decode(value, validate=True)
    except (binascii.Error, ValueError) as exc:
        raise ConfigError(f"{name} must be base64") from exc
