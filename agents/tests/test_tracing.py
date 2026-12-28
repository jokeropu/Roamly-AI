import pytest
from langgraph.errors import GraphInterrupt
from opentelemetry import trace
from opentelemetry.sdk.trace import TracerProvider
from opentelemetry.sdk.trace.export import SimpleSpanProcessor
from opentelemetry.sdk.trace.export.in_memory_span_exporter import InMemorySpanExporter

from roamly_agents.tracing import span, tool_client


async def test_steps_join_the_callers_trace_and_hold_no_error_text() -> None:
    seen = InMemorySpanExporter()
    provider = TracerProvider()
    provider.add_span_processor(SimpleSpanProcessor(seen))
    trace.set_tracer_provider(provider)

    caller = {"traceparent": f"00-{'1' * 32}-{'2' * 16}-01"}
    with span("agents", caller):
        async with tool_client({"Authorization": "Bearer x"}) as client:
            sent = client.headers
        with pytest.raises(ValueError, match="my secret trip"), span("model", which=1):
            raise ValueError("my secret trip")
        with pytest.raises(GraphInterrupt), span("ask"):
            raise GraphInterrupt()

    model, ask, agents = seen.get_finished_spans()
    assert {s.context.trace_id for s in (model, ask, agents)} == {int("1" * 32, 16)}
    assert sent["traceparent"].split("-")[1:3] == ["1" * 32, f"{agents.context.span_id:016x}"]
    assert sent["authorization"] == "Bearer x"
    assert "secret" not in model.to_json()
    assert (model.status.is_ok, ask.status.is_ok) == (False, True)
