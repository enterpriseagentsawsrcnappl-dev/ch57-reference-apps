"""W3C trace context across the SQS boundary.

Traceparent and tracestate travel as SQS message attributes. A persisted
context on an outbox record takes precedence over a publisher-local one.
Invalid headers are dropped, not trusted. Without OpenTelemetry installed,
extraction and injection are safe no-ops.
"""
from __future__ import annotations

import re
from dataclasses import dataclass
from typing import Any, Mapping

_TRACEPARENT_RE = re.compile(r"^([0-9a-f]{2})-([0-9a-f]{32})-([0-9a-f]{16})-([0-9a-f]{2})$")
_TRACESTATE_KEY_RE = re.compile(r"^[a-z0-9_\-*/@]{1,256}$")
MAX_TRACESTATE_LENGTH = 512
MAX_TRACESTATE_MEMBERS = 32


@dataclass(frozen=True)
class TraceContext:
    traceparent: str
    tracestate: str | None = None

    @classmethod
    def from_fields(cls, traceparent: str | None, tracestate: str | None = None) -> "TraceContext | None":
        if not traceparent or not valid_traceparent(traceparent):
            return None
        if tracestate is not None and not valid_tracestate(tracestate):
            tracestate = None
        return cls(traceparent=traceparent, tracestate=tracestate)


def valid_traceparent(value: str) -> bool:
    match = _TRACEPARENT_RE.match(value)
    if not match:
        return False
    version, trace_id, parent_id, _flags = match.groups()
    return version != "ff" and trace_id != "0" * 32 and parent_id != "0" * 16


def valid_tracestate(value: str) -> bool:
    if len(value) > MAX_TRACESTATE_LENGTH:
        return False
    members = [m.strip() for m in value.split(",") if m.strip()]
    if not members or len(members) > MAX_TRACESTATE_MEMBERS:
        return False
    for member in members:
        key, sep, val = member.partition("=")
        if not sep or not _TRACESTATE_KEY_RE.match(key) or not val:
            return False
    return True


def choose_context(persisted: TraceContext | None, local: TraceContext | None) -> TraceContext | None:
    """The originating API context persisted with the outbox record wins."""
    return persisted or local


def to_message_attributes(context: TraceContext | None) -> dict[str, Any]:
    if context is None:
        return {}
    attributes: dict[str, Any] = {
        "traceparent": {"DataType": "String", "StringValue": context.traceparent}
    }
    if context.tracestate:
        attributes["tracestate"] = {"DataType": "String", "StringValue": context.tracestate}
    return attributes


def from_message_attributes(attributes: Mapping[str, Any] | None) -> TraceContext | None:
    if not attributes:
        return None
    traceparent = (attributes.get("traceparent") or {}).get("StringValue")
    tracestate = (attributes.get("tracestate") or {}).get("StringValue")
    return TraceContext.from_fields(traceparent, tracestate)


def extract_parent(context: TraceContext | None) -> Any | None:
    """Return an OpenTelemetry parent Context when the SDK is installed, else None."""
    if context is None:
        return None
    try:
        from opentelemetry import propagate
    except ImportError:
        return None
    carrier = {"traceparent": context.traceparent}
    if context.tracestate:
        carrier["tracestate"] = context.tracestate
    return propagate.extract(carrier)
