"""Runs each agent through the real Gemini client against a local server, to catch formats the client refuses."""

import datetime as dt
import json
import threading
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer

import pytest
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
            data = json.dumps(body).encode()
            self.send_response(200)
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
    yield ModelBrain(model), answers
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
        (lambda b, m: b.review(TRIP, [], DRAFT, {}, m), {"problems": []}),
    ],
)
async def test_typed_answers_are_accepted(gemini, ask, answer):
    brain, answers = gemini
    answers.append({"text": json.dumps(answer)})
    await ask(brain, Meter(0, 9))
    assert not answers
