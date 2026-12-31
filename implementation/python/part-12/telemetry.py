"""Optional OpenTelemetry SDK bootstrap with an operational attribute allowlist.

With no OTEL_EXPORTER_OTLP_TRACES_ENDPOINT the module stays a no-op, so local
tests need no exporter. Prompts, model responses, tokens, raw tenant IDs and
task payloads are never span attributes.
"""
from __future__ import annotations

import os
from contextlib import contextmanager
from typing import Any, Iterator, Mapping

ENDPOINT_ENV = "OTEL_EXPORTER_OTLP_TRACES_ENDPOINT"
ALLOWED_ATTRIBUTES = frozenset({
    "eaip.component",
    "eaip.outcome",
    "eaip.attempt",
    "eaip.policy.decision",
    "eaip.model.profile",
    "eaip.queue.batch_size",
    "eaip.outbox.published",
    "eaip.http.status_code",
})


class TelemetryConfigError(RuntimeError):
    """An endpoint is configured but the SDK or exporter is not installed."""


class _NoopSpan:
    def set_attribute(self, key: str, value: Any) -> None:
        return None


class _NoopTracer:
    @contextmanager
    def start_as_current_span(self, name: str, **_: Any) -> Iterator[_NoopSpan]:
        yield _NoopSpan()


_state: dict[str, Any] = {"tracer": None}


def safe_attributes(attributes: Mapping[str, Any]) -> dict[str, Any]:
    """Drop any attribute outside the operational allowlist."""
    return {k: v for k, v in attributes.items() if k in ALLOWED_ATTRIBUTES}


def _import_sdk() -> Any:
    from opentelemetry.exporter.otlp.proto.http.trace_exporter import OTLPSpanExporter
    from opentelemetry.sdk.resources import Resource
    from opentelemetry.sdk.trace import TracerProvider
    from opentelemetry.sdk.trace.export import BatchSpanProcessor
    return OTLPSpanExporter, Resource, TracerProvider, BatchSpanProcessor


def init_tracing(environ: Mapping[str, str] | None = None, service_name: str = "eaip-worker") -> bool:
    """Configure a batch OTLP/HTTP exporter when an endpoint is set. Returns True if active."""
    env = os.environ if environ is None else environ
    endpoint = env.get(ENDPOINT_ENV)
    if not endpoint:
        _state["tracer"] = None
        return False
    try:
        exporter_cls, resource_cls, provider_cls, processor_cls = _import_sdk()
    except ImportError as exc:
        raise TelemetryConfigError("OTLP endpoint configured but OpenTelemetry SDK is not installed") from exc
    from opentelemetry import trace

    provider = provider_cls(resource=resource_cls.create({"service.name": service_name}))
    provider.add_span_processor(processor_cls(exporter_cls(endpoint=endpoint)))
    trace.set_tracer_provider(provider)
    _state["tracer"] = provider.get_tracer("eaip")
    return True


def get_tracer() -> Any:
    if _state["tracer"] is not None:
        return _state["tracer"]
    try:
        from opentelemetry import trace
    except ImportError:
        return _NoopTracer()
    return trace.get_tracer("eaip")


@contextmanager
def span(name: str, attributes: Mapping[str, Any] | None = None) -> Iterator[Any]:
    tracer = get_tracer()
    with tracer.start_as_current_span(name) as active:
        for key, value in safe_attributes(attributes or {}).items():
            active.set_attribute(key, value)
        yield active
