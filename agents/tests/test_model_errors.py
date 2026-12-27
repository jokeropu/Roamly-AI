import httpx
import httpx2
import pytest
from langchain_core.exceptions import (
    ModelAuthenticationError,
    ModelInvalidRequestError,
    ModelNotFoundError,
    ModelRateLimitError,
    ModelTimeoutError,
)

from roamly_agents.brain import SampleBrain
from roamly_agents.runner import Execute, execute

from .conftest import FIRST, FULL


async def events_until_failure(harness, error):
    class Fails(SampleBrain):
        async def understand(self, *a):
            raise error

    events = []
    try:
        async for e in execute(harness(brain=Fails()).graph, FIRST, Execute(request_text=FULL), 30):
            events.append(e)
    except type(error):
        return events, True
    return events, False


@pytest.mark.parametrize(
    ("error", "words"),
    [
        (ModelInvalidRequestError("400 API key not valid SECRET"), "did not accept"),
        (ModelAuthenticationError("key=SECRET"), "did not accept"),
        (ModelNotFoundError("SECRET"), "was not found"),
    ],
)
async def test_setup_errors_end_the_run_at_once(harness, error, words):
    events, raised = await events_until_failure(harness, error)
    assert not raised and events[-1]["type"] == "run.error"
    assert words in events[-1]["data"]["message"] and "SECRET" not in str(events)


@pytest.mark.parametrize(
    ("error", "words"),
    [
        (ModelRateLimitError("SECRET"), "usage limit"),
        (ModelTimeoutError("SECRET"), "too long"),
        (httpx.ReadTimeout("SECRET"), "too long"),
        (httpx2.ReadTimeout("SECRET"), "too long"),
        (httpx2.ConnectError("SECRET"), "could not be reached"),
    ],
)
async def test_passing_errors_are_tried_again_with_a_reason(harness, error, words):
    events, raised = await events_until_failure(harness, error)
    assert raised and events[-1]["type"] == "run.problem"
    assert words in events[-1]["data"]["message"] and "SECRET" not in str(events)
