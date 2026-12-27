"""Starts, continues or resumes a run and reports it as a stream of events."""

import asyncio
import logging
from collections.abc import AsyncIterator
from typing import Any
from uuid import UUID

from langchain_core.exceptions import (
    ModelAPIError,
    ModelAuthenticationError,
    ModelConnectionError,
    ModelInvalidRequestError,
    ModelNotFoundError,
    ModelPermissionDeniedError,
    ModelRateLimitError,
    ModelTimeoutError,
)
from langgraph.types import Command
from pydantic import BaseModel, Field

from .brain import AgentError
from .guard import screen

log = logging.getLogger(__name__)

SETTINGS = "Whoever runs Roamly needs to check "
# Trying again cannot fix these.
SETUP_ERRORS = {
    ModelAuthenticationError: f"The language model did not accept Roamly's key. {SETTINGS}the key in .env.",
    ModelPermissionDeniedError: f"Roamly's key may not use this language model. {SETTINGS}the key and its project.",
    ModelNotFoundError: f"The language model that Roamly is set to use was not found. {SETTINGS}MODEL_NAME in .env.",
}
# These may pass, so the run is tried again. The reason is shown if it still fails.
PASSING_ERRORS = {
    ModelRateLimitError: "The language model's usage limit has been reached. Please try again later.",
    ModelTimeoutError: "The language model took too long to answer. Please try again in a few minutes.",
    ModelConnectionError: "The language model could not be reached. Please try again in a few minutes.",
    ModelAPIError: "The language model is having problems. Please try again in a few minutes.",
}


def classify(e: Exception) -> type[Exception]:
    """The kind of model error, also for the errors that client libraries pass on as they are."""
    # Gemini reports a wrong key as a bad request.
    if isinstance(e, ModelInvalidRequestError) and "api key" in str(e).lower():
        return ModelAuthenticationError
    # Matched by name, because the clients use two versions of the same HTTP library.
    names = {kind.__name__ for kind in type(e).__mro__}
    if names & {"TimeoutError", "TimeoutException"}:
        return ModelTimeoutError
    return ModelConnectionError if "TransportError" in names else type(e)


def reason(e: Exception, reasons: dict[Any, str]) -> str:
    found = classify(e)
    return next((text for kind, text in reasons.items() if issubclass(found, kind)), "")


class Resume(BaseModel):
    question_id: str
    answer: str = Field(max_length=500)


class Preferences(BaseModel):
    home_city: str = Field("", max_length=100)
    needs: list[str] = Field(default_factory=list, max_length=10)


class Revise(BaseModel):
    base_run_id: UUID
    change: str = Field(min_length=1, max_length=1000)


class Execute(BaseModel):
    request_text: str = Field(min_length=1, max_length=2000)
    preferences: Preferences | None = None
    revise: Revise | None = None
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
                if req.preferences:
                    graph_input["preferences"] = req.preferences.model_dump()
                if req.revise:
                    graph_input |= {"change": req.revise.change, "base": await earlier(graph, req.revise.base_run_id)}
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
    except Exception as e:
        # Work that was paid for counts towards the traveller's limit even when the run fails.
        state = await graph.aget_state(config)
        yield {"type": "run.usage", "data": state.values.get("usage", {})}
        if final := str(e) if isinstance(e, AgentError) else reason(e, SETUP_ERRORS):
            if not isinstance(e, AgentError):
                log.error("language model setup problem: %s", e)
            yield {"type": "run.error", "data": {"message": final}}
            return
        if why := reason(e, PASSING_ERRORS):
            yield {"type": "run.problem", "data": {"message": why}}
        raise


async def earlier(graph: Any, run_id: UUID) -> dict[str, Any]:
    """What a change needs from the run that made the plan."""
    values = (await graph.aget_state({"configurable": {"thread_id": str(run_id)}})).values
    if not values.get("plan"):
        raise AgentError("This plan can no longer be changed. Please start a new trip.")
    base = {k: values.get(k, []) for k in ("trip", "draft", "notices", "plan")}
    return base | {"results": [screen(r) for r in values["results"]]}


def closing(state: Any) -> Event:
    values = state.values
    usage = values.get("usage", {})
    if state.interrupts:
        return {"type": "run.waiting", "data": {"question": state.interrupts[0].value, "usage": usage}}
    if values.get("refused"):
        message = (
            "That does not look like a change to this trip, so the plan is as it was. Tell me what to change in it."
            if values.get("change")
            else "Roamly can only help with planning trips. Tell me where and when you would like to travel."
        )
        return {"type": "run.refused", "data": {"message": message, "usage": usage}}
    plan = values["plan"]
    return {"type": "plan.ready", "data": {"title": plan["title"], "plan": plan, "usage": usage}}
