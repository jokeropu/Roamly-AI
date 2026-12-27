"""The LangGraph workflow: intake, optional question, supervisor, parallel specialists, itinerary."""

import datetime as dt
import logging
import operator
from collections.abc import Awaitable, Callable
from typing import Annotated, Any, TypedDict

from langgraph.config import get_stream_writer
from langgraph.graph import END, START, StateGraph
from langgraph.types import Send, interrupt

from .brain import AgentError, Brain, Meter
from .models import TripRequest
from .planning import build_plan, options_by_id, problems, question_text, repair
from .toolbox import Toolbox

log = logging.getLogger(__name__)

MAX_QUESTIONS = 3
LABELS = {
    "intake": "Reading your request",
    "supervisor": "Choosing specialists",
    "flights": "Finding flights",
    "weather": "Checking the weather",
    "activities": "Finding places",
    "itinerary": "Writing the itinerary",
}


def add_usage(a: dict[str, int], b: dict[str, int]) -> dict[str, int]:
    return {k: a.get(k, 0) + b.get(k, 0) for k in a | b}


class State(TypedDict, total=False):
    request_text: str
    answers: Annotated[list[dict[str, str]], operator.add]
    trip: dict[str, Any]
    missing: list[str]
    refused: bool
    agents: list[str]
    results: Annotated[list[dict[str, Any]], operator.add]
    notices: Annotated[list[str], operator.add]
    usage: Annotated[dict[str, int], add_usage]
    plan: dict[str, Any]


def emit(kind: str, agent: str, **data: Any) -> None:
    get_stream_writer()({"type": kind, "data": {"agent": agent, "label": LABELS[agent], **data}})


def build_graph(
    brain: Brain,
    tools: Toolbox,
    max_calls: int,
    checkpointer: Any,
    today: Callable[[], dt.date] | None = None,
) -> Any:
    now = today or (lambda: dt.datetime.now(dt.UTC).date())

    def meter(state: State) -> Meter:
        return Meter(state.get("usage", {}).get("model_calls", 0), max_calls)

    async def intake(state: State) -> State:
        emit("agent.started", "intake")
        m = meter(state)
        trip = await brain.understand(state["request_text"], state.get("answers", []), now(), m)
        missing = trip.missing(now()) if trip.on_topic else []
        if missing and len(state.get("answers", [])) >= MAX_QUESTIONS:
            raise AgentError(
                "I still could not work out the trip details. Start a new trip with the places, date and length."
            )
        summary = "Some details are missing" if missing else (trip.place if trip.on_topic else "Not a trip request")
        emit("agent.finished", "intake", summary=summary)
        return {
            "trip": trip.model_dump(),
            "missing": missing,
            "refused": not trip.on_topic,
            "usage": m.usage(),
        }

    # The pause has its own node because LangGraph runs the whole node again on resume.
    async def ask(state: State) -> State:
        text = question_text(state["missing"])
        number = len(state.get("answers", [])) + 1
        answer = interrupt({"id": f"q{number}", "text": text, "missing": state["missing"]})
        return {"answers": [{"question": text, "answer": str(answer)}]}

    async def supervisor(state: State) -> State:
        emit("agent.started", "supervisor")
        m = meter(state)
        trip = TripRequest(**state["trip"])
        choice = await brain.choose(trip, m)
        # The model proposes and code decides: no flight search without a starting city.
        agents = [
            name
            for name, on in (
                ("flights", choice.flights and trip.wants_flights and bool(trip.origin_city)),
                ("weather", choice.weather),
                ("activities", choice.activities),
            )
            if on
        ]
        emit("agent.finished", "supervisor", summary=", ".join(agents).capitalize() or "No specialists needed")
        return {"agents": agents, "usage": m.usage()}

    def specialist(
        name: str,
        work: Callable[[TripRequest, Callable[..., Awaitable[dict[str, Any]]], Meter], Awaitable[None]],
    ) -> Any:
        async def node(state: State) -> State:
            emit("agent.started", name)
            trip, m = TripRequest(**state["trip"]), meter(state)
            results: list[dict[str, Any]] = []

            async def search(tool: str, args: dict[str, Any]) -> dict[str, Any]:
                full = args | fixed_args(tool, trip)
                emit("tool.called", name, tool=tool)
                res = await tools.call(tool, full)
                results.append(res)
                return res

            failed = False
            try:
                await work(trip, search, m)
            except Exception:  # one specialist failing must not lose the others' work
                log.exception("%s agent failed", name)
                failed = True
            found = sum(len(r["items"]) for r in results)
            notices = []
            if not found:
                reasons = [r["reason"] for r in results if r.get("reason")]
                why = reasons[0] if reasons else "the search did not finish"
                notices = [f"{LABELS[name].split(' ', 1)[1].capitalize()}: unavailable, because {why}."]
            elif failed:
                notices = [f"{LABELS[name]}: the search stopped early, so options may be limited."]
            emit("agent.finished", name, ok=bool(found), summary=f"{found} results" if found else "Unavailable")
            return {"results": results, "notices": notices, "usage": m.usage()}

        return node

    async def weather_work(trip: TripRequest, search: Any, m: Meter) -> None:
        await search("get_weather", {})

    async def itinerary(state: State) -> State:
        emit("agent.started", "itinerary")
        trip, results, m = TripRequest(**state["trip"]), state.get("results", []), meter(state)
        draft = await brain.write(trip, results, None, [], m)
        faults = problems(draft, trip, results)
        if faults:
            emit("agent.progress", "itinerary", summary="Fixing problems in the draft")
            draft = await brain.write(trip, results, draft, faults, m)
            if left := problems(draft, trip, results):
                log.warning("draft repaired in code: %d problems left", len(left))
                draft = repair(draft, trip, results)
        notices = trip.assumptions + state.get("notices", [])
        flight = options_by_id(results, "search_flights").get(draft.flight_id)
        if (
            flight
            and trip.budget_amount
            and flight["currency"] == trip.currency
            and flight["price"] > trip.budget_amount
        ):
            notices = [*notices, "The flight alone costs more than your budget."]
        emit("agent.finished", "itinerary", summary=f"{len(draft.days)} days planned")
        return {"plan": build_plan(draft, trip, results, notices), "usage": m.usage()}

    def after_intake(state: State) -> str:
        if state["refused"]:
            return END
        return "ask" if state["missing"] else "supervisor"

    def fan_out(state: State) -> list[Send] | str:
        return [Send(a, state) for a in state["agents"]] or "itinerary"

    g = StateGraph(State)
    g.add_node("intake", intake)
    g.add_node("ask", ask)
    g.add_node("supervisor", supervisor)
    g.add_node("flights", specialist("flights", brain.find_flights))
    g.add_node("weather", specialist("weather", weather_work))
    g.add_node("activities", specialist("activities", brain.find_activities))
    g.add_node("itinerary", itinerary)
    g.add_edge(START, "intake")
    g.add_conditional_edges("intake", after_intake, ["ask", "supervisor", END])
    g.add_edge("ask", "intake")
    g.add_conditional_edges("supervisor", fan_out, ["flights", "weather", "activities", "itinerary"])
    for name in ("flights", "weather", "activities"):
        g.add_edge(name, "itinerary")
    g.add_edge("itinerary", END)
    return g.compile(checkpointer=checkpointer)


def fixed_args(tool: str, trip: TripRequest) -> dict[str, Any]:
    """Facts the traveller gave. Code supplies them so a model cannot change them."""
    dates = trip.dates()
    if tool == "search_flights":
        back = {"return_date": dates[-1]} if len(dates) > 1 else {}
        return {"depart_date": dates[0], "adults": trip.travellers, "currency": trip.currency, **back}
    if tool == "get_weather":
        return {"place": trip.place, "start_date": dates[0], "end_date": dates[-1]}
    if tool == "search_places":
        return {"place": trip.place, "limit": 12}
    return {}
