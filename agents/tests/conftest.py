import datetime as dt
from typing import Any

import pytest
from langgraph.checkpoint.memory import InMemorySaver

from roamly_agents.brain import SampleBrain
from roamly_agents.graph import build_graph
from roamly_agents.runner import Execute, Resume, Revise, execute

TODAY = dt.date(2027, 1, 10)
FULL = "3 days in Tokyo from Dhaka starting 2027-03-05 with a budget of $1200"


FIRST, SECOND, THIRD = (f"00000000-0000-0000-0000-00000000000{n}" for n in (1, 2, 3))


class FakeTools:
    """Stands in for the Go tool server and records what was asked."""

    def __init__(self, down: tuple[str, ...] = ()) -> None:
        self.down = down
        self.calls: list[tuple[str, dict[str, Any]]] = []

    async def call(self, tool: str, args: dict[str, Any]) -> dict[str, Any]:
        self.calls.append((tool, args))
        base = {"tool": tool, "source": tool, "checked_at": "2027-01-10T00:00:00Z", "sample": True}
        if tool in self.down:
            return base | {"status": "unavailable", "reason": "it is closed", "items": []}
        items: dict[str, list[dict[str, Any]]] = {
            "search_flights": [
                {"id": "fl_a", "airline": "A", "price": 700.0, "currency": "USD"},
                {"id": "fl_b", "airline": "B", "price": 500.0, "currency": "USD"},
            ],
            "search_hotels": [
                {"id": "ht_a", "name": "Plain", "nights": 2, "total": 200.0, "pay_at_hotel": 10.0, "currency": "USD"},
                {"id": "ht_b", "name": "Grand", "nights": 2, "total": 900.0, "pay_at_hotel": 0.0, "currency": "USD"},
            ],
            "get_exchange_rate": [
                {"from": args.get("from"), "to": args.get("to"), "rate": 120.0, "date": "2027-01-08"}
            ],
            "search_places": [
                {"id": f"pl_{args.get('category')}{i}", "name": f"P{i}", "category": args.get("category")}
                for i in range(3)
            ],
            "search_web": [{"id": "wb_1", "title": "T", "url": "https://example.com", "excerpt": "E"}],
            "get_weather": [{"date": "2027-03-05", "min_c": 5, "max_c": 12}],
        }
        return base | {"status": "ok", "items": items[tool]}


class Harness:
    def __init__(self, brain: Any = None, tools: Any = None, max_calls: int = 20) -> None:
        self.tools = tools or FakeTools()
        self.graph = build_graph(brain or SampleBrain(), self.tools, max_calls, InMemorySaver(), today=lambda: TODAY)

    async def run(
        self,
        text: str = FULL,
        answer: tuple[str, str] | None = None,
        run_id: str = FIRST,
        change: tuple[str, str] | None = None,
    ) -> list[dict[str, Any]]:
        resume = Resume(question_id=answer[0], answer=answer[1]) if answer else None
        revise = Revise(base_run_id=change[0], change=change[1]) if change else None
        request = Execute(request_text=text, resume=resume, revise=revise)
        return [e async for e in execute(self.graph, run_id, request, 30)]


@pytest.fixture
def harness() -> type[Harness]:
    return Harness
