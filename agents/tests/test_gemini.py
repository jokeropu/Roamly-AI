"""Runs each agent through the real Gemini client against a local server, to catch formats the client refuses."""

import datetime as dt
import json
import threading
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer

import pytest
from langchain_core.exceptions import ModelRateLimitError
from langchain_google_genai import ChatGoogleGenerativeAI

from roamly_agents.brain import Meter, ModelBrain
from roamly_agents.models import Draft, TripRequest

TRIP = TripRequest(
    on_topic=True, destination_city="Istanbul", origin_city="Dhaka", start_date="2027-04-09", days=1, travellers=2
)
DRAFT = Draft(summary="s", days=[])
CHOICE = {"flights": True, "stays": True, "weather": True, "activities": True, "reason": "r"}
REVISION = {"on_topic": True, "trip": TRIP.model_dump(), "search_again": ["stays"]}


@pytest.fixture
def gemini():
    """Returns a brain and the list of answers that the server gives, in order."""
    answers: list[dict] = []

    class Handler(BaseHTTPRequestHandler):
        def do_POST(self):
            self.rfile.read(int(self.headers["content-length"]))
            part = answers.pop(0)
            body = {"candidates": [{"content": {"role": "model", "parts": [part]}, "finishReason": "STOP"}]}
            status = part["error"]["code"] if "error" in part else 200
            if status != 200:
                body = part
            data = json.dumps(body).encode()
            self.send_response(status)
            self.send_header("content-type", "application/json")
            self.send_header("content-length", str(len(data)))
            self.end_headers()
            self.wfile.write(data)

        def log_message(self, *a):
            pass

    server = ThreadingHTTPServer(("127.0.0.1", 0), Handler)
    threading.Thread(target=server.serve_forever, daemon=True).start()
    model = ChatGoogleGenerativeAI(
        model="gemini-3.8-flash",
        google_api_key="x",
        max_retries=1,
        base_url=f"http://127.0.0.1:{server.server_port}",
    )
    waited: list[float] = []

    async def sleep(seconds):
        waited.append(seconds)

    brain = ModelBrain(model, sleep=sleep)
    brain.waited = waited
    yield brain, answers
    server.shutdown()
    server.server_close()


@pytest.mark.parametrize(
    ("agent", "tool", "args"),
    [
        ("find_flights", "search_flights", {"origin_airport": "DAC", "destination_airport": "IST"}),
        ("find_stays", "search_hotels", {"min_stars": 4}),
        ("find_activities", "search_places", {"category": "food"}),
        ("find_activities", "search_web", {"query": "Istanbul"}),
    ],
)
async def test_specialists_can_search(gemini, agent, tool, args):
    brain, answers = gemini
    answers += [{"functionCall": {"name": tool, "args": args}}, {"text": "done"}]
    asked = []

    async def search(name, given):
        asked.append((name, list(given.values())))
        return {"tool": name, "status": "ok", "items": []}

    await getattr(brain, agent)(TRIP, search, Meter(0, 9))
    assert asked == [(tool, list(args.values()))] and not answers


@pytest.mark.parametrize(
    ("ask", "answer"),
    [
        (lambda b, m: b.understand("hi", [], dt.date(2027, 1, 1), m), TRIP.model_dump()),
        (lambda b, m: b.revise(TRIP, {}, "better hotel", [], dt.date(2027, 1, 1), m), REVISION),
        (lambda b, m: b.choose(TRIP, m), CHOICE),
        (lambda b, m: b.write(TRIP, [], None, [], m), DRAFT.model_dump()),
        (lambda b, m: b.closing_days(TRIP, [], m), {"places": [{"id": "a", "closed_on": ["Sunday"]}]}),
        (lambda b, m: b.review(TRIP, [], DRAFT, {}, m), {"problems": []}),
    ],
)
async def test_typed_answers_are_accepted(gemini, ask, answer):
    brain, answers = gemini
    answers.append({"text": json.dumps(answer)})
    await ask(brain, Meter(0, 9))
    assert not answers


def limit(period: str, hint: str) -> dict:
    quota = f"GenerateRequestsPer{period}PerProjectPerModel-FreeTier"
    return {
        "error": {
            "code": 429,
            "message": f"You exceeded your current quota. Please retry in {hint}.",
            "status": "RESOURCE_EXHAUSTED",
            "details": [
                {"@type": "type.googleapis.com/google.rpc.QuotaFailure", "violations": [{"quotaId": quota}]},
            ],
        }
    }


BUSY = {"error": {"code": 503, "message": "This model is currently experiencing high demand.", "status": "UNAVAILABLE"}}


@pytest.mark.parametrize(("error", "seconds"), [(limit("Minute", "56.935728655s"), 57.9), (BUSY, 3)])
async def test_a_short_limit_is_waited_out(gemini, error, seconds):
    brain, answers = gemini
    answers += [error, {"text": json.dumps({"problems": []})}]
    m = Meter(0, 9)
    assert await brain.review(TRIP, [], DRAFT, {}, m) == []
    assert brain.waited == [pytest.approx(seconds, abs=0.1)] and m.calls == 2


@pytest.mark.parametrize("hint", ["11h31m55.2s", "40s"])
async def test_a_daily_limit_is_not_waited_for(gemini, hint):
    brain, answers = gemini
    answers.append(limit("Day", hint))
    with pytest.raises(ModelRateLimitError):
        await brain.review(TRIP, [], DRAFT, {}, Meter(0, 9))
    assert not brain.waited


async def test_a_limit_that_stays_is_reported(gemini):
    brain, answers = gemini
    answers += [limit("Minute", "20s")] * 3
    with pytest.raises(ModelRateLimitError):
        await brain.review(TRIP, [], DRAFT, {}, Meter(0, 9))
    assert len(brain.waited) == 2 and not answers
