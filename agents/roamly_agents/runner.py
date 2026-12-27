"""Starts, continues or resumes a run and reports it as a stream of events."""

import asyncio
import logging
from collections.abc import AsyncIterator
from typing import Any

from langgraph.types import Command
from pydantic import BaseModel, Field

from .brain import AgentError

log = logging.getLogger(__name__)


class Resume(BaseModel):
    question_id: str
    answer: str = Field(max_length=500)


class Execute(BaseModel):
    request_text: str = Field(min_length=1, max_length=2000)
    resume: Resume | None = None


Event = dict[str, Any]


async def execute(graph: Any, run_id: str, req: Execute, limit_seconds: int) -> AsyncIterator[Event]:
    """Safe to repeat: the saved state decides what is left to do.

    An error other than AgentError is raised, so the caller sees a cut-off stream and retries.
    """
    config = {"configurable": {"thread_id": run_id}}
    try:
        async with asyncio.timeout(limit_seconds):
            state = await graph.aget_state(config)
            graph_input: Any = None
            if not state.values:
                graph_input = {
                    "request_text": req.request_text,
                    "answers": [],
                    "results": [],
                    "notices": [],
                    "usage": {},
                }
            elif state.interrupts:
                # A repeated job may carry the answer to an earlier question.
                if req.resume and state.interrupts[0].value["id"] == req.resume.question_id:
                    graph_input = Command(resume=req.resume.answer)
                else:
                    yield closing(state)
                    return
            elif not state.next:
                yield closing(state)
                return
            async for event in graph.astream(graph_input, config, stream_mode="custom"):
                yield event
            yield closing(await graph.aget_state(config))
    except AgentError as e:
        yield {"type": "run.error", "data": {"message": str(e)}}


def closing(state: Any) -> Event:
    values = state.values
    usage = values.get("usage", {})
    if state.interrupts:
        return {"type": "run.waiting", "data": {"question": state.interrupts[0].value, "usage": usage}}
    if values.get("refused"):
        message = "Roamly can only help with planning trips. Tell me where and when you would like to travel."
        return {"type": "run.refused", "data": {"message": message, "usage": usage}}
    plan = values["plan"]
    return {"type": "plan.ready", "data": {"title": plan["title"], "plan": plan, "usage": usage}}
