"""Records how long each step takes. It is off unless OTEL_EXPORTER_OTLP_ENDPOINT is set.

Spans carry names and numbers only: no request text, answer or key."""

import functools
import os
import ssl
from collections.abc import Awaitable, Callable, Iterator, Mapping
from contextlib import contextmanager
from typing import Any

import httpx
from langgraph.errors import GraphBubbleUp
from opentelemetry import trace
from opentelemetry.trace import Span, StatusCode
from opentelemetry.trace.propagation.tracecontext import TraceContextTextMapPropagator

tracer = trace.get_tracer("roamly")
trace_format = TraceContextTextMapPropagator()


def start() -> Callable[[], None]:
    """Set up the export and return a function that sends what is left."""
    if not os.environ.get("OTEL_EXPORTER_OTLP_ENDPOINT"):
        return lambda: None
    # Loaded only when needed, because a small host has little memory to spare.
    from opentelemetry.exporter.otlp.proto.http.trace_exporter import OTLPSpanExporter
    from opentelemetry.sdk.resources import Resource
    from opentelemetry.sdk.trace import TracerProvider
    from opentelemetry.sdk.trace.export import BatchSpanProcessor

    provider = TracerProvider(resource=Resource({"service.name": "agents"}))
    provider.add_span_processor(BatchSpanProcessor(OTLPSpanExporter()))
    trace.set_tracer_provider(provider)
    return provider.shutdown


@contextmanager
def span(name: str, headers: Mapping[str, str] | None = None, **attributes: Any) -> Iterator[Span]:
    """One step. With headers, it continues the trace of the service that called."""
    parent = trace_format.extract(headers) if headers is not None else None
    marks = {f"roamly.{k}": v for k, v in attributes.items()}
    # An error's text can quote a request, so only its type is kept.
    with tracer.start_as_current_span(
        name, parent, attributes=marks, record_exception=False, set_status_on_exception=False
    ) as s:
        try:
            yield s
        except GraphBubbleUp:  # the graph pauses for an answer, which is not a failure
            raise
        except Exception as e:
            s.set_status(StatusCode.ERROR, type(e).__name__)
            raise


def traced[S, R](name: str, node: Callable[[S], Awaitable[R]]) -> Callable[[S], Awaitable[R]]:
    @functools.wraps(node)
    async def run(state: S) -> R:
        with span(name):
            return await node(state)

    return run


def tool_client(
    headers: dict[str, str] | None = None, timeout: httpx.Timeout | None = None, auth: httpx.Auth | None = None
) -> httpx.AsyncClient:
    """The usual client for the tool server, which also tells it the current step.

    All clients share one set of certificates, because loading them for each call took most of a call's time."""
    headers = dict(headers or {})
    trace_format.inject(headers)
    return httpx.AsyncClient(
        headers=headers,
        timeout=timeout or httpx.Timeout(30, read=300),
        auth=auth,
        verify=certificates(),
    )


@functools.cache
def certificates() -> ssl.SSLContext:
    return httpx.create_ssl_context()
