"""The LangGraph workflow.

Intake, with a pause for missing details, then a supervisor and parallel specialists. After that the itinerary is
written, checked by code and reviewed, and goes back to the writer at most twice.

A change to a finished plan is a new run that starts from the earlier run's saved results. Only the specialists that
the change affects search again. The earlier run is never altered, so its plan stays available.
"""

import datetime as dt
import logging
import operator
from collections.abc import Awaitable, Callable
from typing import Annotated, Any, TypedDict

from langgraph.config import get_stream_writer
from langgraph.graph import END, START, StateGraph
from langgraph.types import Send, interrupt

from .brain import AgentError, Brain, Meter
from .budget import Rates, currencies_to_convert, work_out
from .guard import clean, screen, unsafe
from .models import CURRENCY, Draft, TripRequest
from .options import brief
from .planning import (
    ROOM_READY,
    add_dinners,
    build_plan,
    differences,
    early_check_in,
    faults,
    free_repeats,
    keep_dry,
    open_meals,
    question_text,
    repair,
    seat,
    shut,
    wrong_sun,
)
from .toolbox import Toolbox
from .tracing import traced

log = logging.getLogger(__name__)

MAX_QUESTIONS = 3
GAVE_UP = "I still could not work out the trip details. Start a new trip with the places, date and length."
MAX_REWRITES = 2
LABELS = {
    "intake": "Reading your request",
    "revise": "Reading your change",
    "supervisor": "Choosing specialists",
    "flights": "Finding flights",
    "stays": "Finding hotels",
    "weather": "Checking the weather",
    "activities": "Finding places",
    "itinerary": "Writing the itinerary",
    "costs": "Adding up costs",
    "reviewer": "Reviewing the plan",
}
# Missing museums are not mentioned, because small towns have none and code asks for them on every trip.
CATEGORY_NAMES = {"sights": "sights", "food": "restaurants", "beaches": "beaches"}
TOOLS = {
    "flights": ("search_flights",),
    "stays": ("search_hotels",),
    "weather": ("get_weather",),
    "activities": ("search_places", "search_web"),
}
# When one of these changes, what the specialist found before no longer fits.
DEPENDS_ON = {
    "flights": ("origin_city", "destination_city", "start_date", "days", "travellers"),
    "stays": ("destination_city", "start_date", "days", "travellers"),
    "weather": ("destination_city", "start_date", "days"),
    "activities": ("destination_city",),
}


def add_usage(a: dict[str, int], b: dict[str, int]) -> dict[str, int]:
    return {k: a.get(k, 0) + b.get(k, 0) for k in a | b}


class State(TypedDict, total=False):
    request_text: str
    answers: Annotated[list[dict[str, str]], operator.add]
    preferences: dict[str, Any]
    trip: dict[str, Any]
    missing: list[str]
    refused: bool
    agents: list[str]
    reason: str
    results: Annotated[list[dict[str, Any]], operator.add]
    notices: Annotated[list[str], operator.add]
    usage: Annotated[dict[str, int], add_usage]
    rates: dict[str, dict[str, Any]]
    draft: dict[str, Any]
    faults: list[str]
    rewrites: int
    review: dict[str, Any]
    plan: dict[str, Any]
    # Only for a change to an earlier plan.
    change: str
    base: dict[str, Any]


def emit(kind: str, agent: str, **data: Any) -> None:
    get_stream_writer()({"type": kind, "data": {"agent": agent, "label": LABELS[agent], **data}})


def topic(agent: str) -> str:
    return LABELS[agent].split(" ", 1)[1].capitalize()


def apply_preferences(trip: TripRequest, saved: dict[str, Any]) -> None:
    """Fill gaps from the traveller's saved preferences, and tell them so."""
    if not trip.on_topic or not saved:
        return
    if trip.wants_flights and not trip.origin_city and saved["home_city"]:
        trip.origin_city = saved["home_city"]
        trip.assumptions.append(f"You leave from {saved['home_city']}, your saved home city.")
    if saved["needs"]:
        trip.needs += [f"{need} (saved earlier, so this request wins if it says otherwise)" for need in saved["needs"]]
        trip.assumptions.append("Your saved preferences were used. " + ". ".join(saved["needs"]) + ".")


def allowed(trip: TripRequest) -> dict[str, bool]:
    """Specialists that can help with this trip. A flight search needs a starting city."""
    return {
        "flights": trip.wants_flights and bool(trip.origin_city),
        "stays": trip.needs_hotel,
        "weather": True,
        "activities": True,
    }


def search_again(old: TripRequest, new: TripRequest, results: list[dict[str, Any]], asked: list[str]) -> list[str]:
    """The model may ask for a search, and code adds each one that the changed facts make necessary."""
    done = {r["tool"] for r in results}
    return [
        agent
        for agent, on in allowed(new).items()
        if on
        and (
            agent in asked
            or done.isdisjoint(TOOLS[agent])
            or any(getattr(old, f) != getattr(new, f) for f in DEPENDS_ON[agent])
            or (agent == "activities" and new.days > old.days)
        )
    ]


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
        # Text from the traveller is cleaned here too, because this service must not rely on its caller.
        trip = await brain.understand(clean(state["request_text"]), clean(state.get("answers", [])), now(), m)
        # The worst that can follow is a question, because nothing is planned without a destination.
        trip.on_topic = trip.on_topic or trip.only_lacks_a_place
        apply_preferences(trip, clean(state.get("preferences", {})))
        missing = trip.missing(now()) if trip.on_topic else []
        if missing and len(state.get("answers", [])) >= MAX_QUESTIONS:
            raise AgentError(GAVE_UP)
        summary = "Some details are missing" if missing else (trip.place if trip.on_topic else "Not a trip request")
        emit("agent.finished", "intake", summary=summary)
        return {
            "trip": trip.model_dump(),
            "missing": missing,
            "refused": not trip.on_topic,
            "usage": m.usage(),
        }

    async def revise(state: State) -> State:
        """Turn a change into an updated request, and keep every earlier result that still fits."""
        emit("agent.started", "revise")
        m, base, answers = meter(state), state["base"], clean(state.get("answers", []))
        old, change = TripRequest(**base["trip"]), clean(state["change"])
        shown = {"plan": base["draft"], "options": [brief(r) for r in base["results"]]}
        wanted = await brain.revise(old, shown, change, answers, now(), m)
        trip = wanted.trip
        moved = trip.destination_city != old.destination_city
        if not moved:
            trip.destination_lat, trip.destination_lon = old.destination_lat, old.destination_lon
        elif (trip.destination_lat, trip.destination_lon) == (old.destination_lat, old.destination_lon):
            trip.destination_lat = trip.destination_lon = 0  # copied from the old city
        trip.on_topic = wanted.on_topic
        said = " ".join([change, *(a["answer"] for a in answers)])
        trip.changes = [*old.changes, said]
        missing = trip.missing(now()) if trip.on_topic else []
        if missing and len(answers) >= MAX_QUESTIONS:
            raise AgentError(GAVE_UP)
        update: State = {
            "trip": trip.model_dump(),
            "missing": missing,
            "refused": not trip.on_topic,
            "usage": m.usage(),
        }
        if missing or not trip.on_topic:
            summary = "Some details are missing" if missing else "Not a change to this trip"
            emit("agent.finished", "revise", summary=summary)
            return update

        agents = search_again(old, trip, base["results"], list(wanted.search_again))
        on = allowed(trip)
        # New flight and hotel results replace old ones, whose prices are out of date. New places add to the old ones.
        dropped = [a for a in TOOLS if not on[a] or (a in agents and (a != "activities" or moved))]
        tools_dropped = {t for a in dropped for t in TOOLS[a]}
        about_dropped = tuple(start for a in {*dropped, *agents} for start in (f"{topic(a)}:", f"{LABELS[a]}:"))
        emit(
            "agent.finished",
            "revise",
            summary="Searching again: " + ", ".join(topic(a).lower() for a in agents) if agents else "No new searches",
        )
        return update | {
            "agents": agents,
            "results": [r for r in base["results"] if r["tool"] not in tools_dropped],
            "notices": [n for n in base["notices"] if not n.startswith(about_dropped)],
            # The old draft is the starting point unless the trip now goes somewhere else.
            "draft": {} if moved else base["draft"],
            "faults": [f"The traveller asked for this change: {said}"],
            # Applying the change is not one of the rewrites that follow a check.
            "rewrites": 0 if moved else -1,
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
        # The model proposes and code decides.
        agents = [name for name, on in allowed(trip).items() if on and getattr(choice, name)]
        reason = "" if unsafe(choice.reason, trip) else clean(choice.reason).strip()[:300]
        summary = ", ".join(agents).capitalize() or "No specialists needed"
        emit("agent.finished", "supervisor", summary=summary, reason=reason)
        return {"agents": agents, "reason": reason, "usage": m.usage()}

    def specialist(
        name: str,
        work: Callable[[TripRequest, Callable[..., Awaitable[dict[str, Any]]], Meter], Awaitable[None]],
    ) -> Any:
        async def node(state: State) -> State:
            emit("agent.started", name)
            trip, m = TripRequest(**state["trip"]), meter(state)
            results: list[dict[str, Any]] = []
            by_category: dict[str, dict[str, Any]] = {}

            async def search(tool: str, args: dict[str, Any]) -> dict[str, Any]:
                full = args | fixed_args(tool, trip)
                emit("tool.called", name, tool=tool)
                res = screen(await tools.call(tool, full))
                results.append(res)
                if "category" in args:
                    by_category[args["category"]] = res
                return res

            failed = False
            try:
                await work(trip, search, m)
            except Exception:  # one specialist failing must not lose the others' work
                log.exception("%s agent failed", name)
                failed = True
            found = sum(len(r["items"]) for r in results)
            notices = []
            # Web advice alone does not give the traveller anywhere to go, so it does not hide missing places.
            main = [r for r in results if r["tool"] == TOOLS[name][0]]
            main_found = any(r["items"] for r in main)
            if not main_found:
                reasons = [r["reason"] for r in main if r.get("reason")]
                why = reasons[0] if reasons else "the search did not finish"
                notices = [f"{topic(name)}: unavailable, because {why}."]
            else:
                # One kind of place can be missing while the others were found.
                notices = [
                    f"{topic(name)}: no {CATEGORY_NAMES[c]}, because {r['reason']}."
                    for c, r in by_category.items()
                    if c in CATEGORY_NAMES and not r["items"] and r.get("reason")
                ]
            if main_found and failed:
                notices += [f"{LABELS[name]}: the search stopped early, so options may be limited."]
            emit("agent.finished", name, ok=bool(found), summary=f"{found} results" if found else "Unavailable")
            return {"results": results, "notices": notices, "usage": m.usage()}

        return node

    async def weather_work(trip: TripRequest, search: Any, m: Meter) -> None:
        await search("get_weather", {})

    async def activities_work(trip: TripRequest, search: Any, m: Meter) -> None:
        asked: set[Any] = set()
        found: list[dict[str, Any]] = []
        lists: list[list[dict[str, Any]]] = []

        async def noted(tool: str, args: dict[str, Any]) -> dict[str, Any]:
            asked.add(args.get("category"))
            res = await search(tool, args)
            if tool == "search_places" and args.get("category") != "food":
                found.extend(res["items"])
                lists.append(res["items"])
            return res

        await brain.find_activities(trip, noted, m)
        # A plan always needs these. Museums are for rain, because the forecast is not known yet.
        for category in ("sights", "food", "museums", *trip.wanted):
            if category not in asked:
                await noted("search_places", {"category": category})
        try:
            names = {p["id"]: {k: p[k] for k in ("id", "name", "about") if p.get(k)} for p in found}
            hours = await brain.opening_hours(trip, list(names.values()), m) if names else []
        except Exception:  # the plan is still worth making
            log.exception("opening hours could not be looked up")
            return
        shut_for_years = {h.id for h in hours if h.no_visitors}
        for items in lists:
            items[:] = [p for p in items if p["id"] not in shut_for_years]
        for p in found:
            for h in hours:
                if h.id == p["id"]:
                    p |= {k: v for k, v in h.model_dump(exclude={"id", "no_visitors"}).items() if v}

    async def itinerary(state: State) -> State:
        emit("agent.started", "itinerary")
        trip, results, m = TripRequest(**state["trip"]), state.get("results", []), meter(state)
        old, wrong = state.get("draft"), state.get("faults", [])
        draft = await brain.write(trip, results, Draft(**old) if old else None, wrong, m)
        rewrites = state.get("rewrites", 0) + (1 if old else 0)
        summary = "Improved after checks" if rewrites > 0 else f"{len(draft.days)} days planned"
        emit("agent.finished", "itinerary", summary=summary)
        return {"draft": draft.model_dump(), "rewrites": rewrites, "faults": [], "usage": m.usage()}

    async def exchange_rates(trip: TripRequest, results: list[dict[str, Any]], known: Rates) -> Rates:
        rates = dict(known)
        for currency in currencies_to_convert(trip, results):
            if currency in rates:
                continue
            res = await tools.call("get_exchange_rate", {"from": currency, "to": CURRENCY})
            for item in res["items"][:1]:
                extra = {k: res.get(k, "") for k in ("source", "source_url", "checked_at", "sample")}
                rates[currency] = item | extra
        return rates

    async def costs(state: State) -> State:
        """Code checks the draft and works out its cost before a model reviews it."""
        emit("agent.started", "costs")
        trip, results, draft = TripRequest(**state["trip"]), state.get("results", []), Draft(**state["draft"])
        rates = await exchange_rates(trip, results, state.get("rates", {}))
        if keep_dry(draft, trip, results):
            log.info("museums moved to rainy days")
        wrong, advice = faults(draft, trip, results, rates)
        may_rewrite = state.get("rewrites", 0) < MAX_REWRITES
        if wrong and not may_rewrite:
            log.warning("draft repaired in code: %d problems left", len(wrong))
            draft, wrong = repair(draft, trip, results), []
        emit(
            "agent.finished",
            "costs",
            summary="Sent back to be fixed" if (wrong or advice) and may_rewrite else "Checked",
        )
        return {"rates": rates, "draft": draft.model_dump(), "faults": [*wrong, *advice] if may_rewrite else []}

    async def reviewer(state: State) -> State:
        emit("agent.started", "reviewer")
        trip, results, m = TripRequest(**state["trip"]), state.get("results", []), meter(state)
        draft = Draft(**state["draft"])
        try:
            found = await brain.review(trip, results, draft, work_out(draft, trip, results, state["rates"]), m)
        except Exception:  # the plan has passed the checks in code, so it is still worth showing
            log.exception("reviewer failed")
            emit("agent.finished", "reviewer", ok=False, summary="Could not finish")
            return {"review": {"done": False, "problems": []}, "usage": m.usage()}
        again = bool(found) and state.get("rewrites", 0) < MAX_REWRITES
        emit("agent.finished", "reviewer", summary="Asked for changes" if again else "Finished")
        return {"review": {"done": True, "problems": found}, "faults": found if again else [], "usage": m.usage()}

    async def meals(state: State) -> State:
        """Code finds a restaurant next to the stop before each open meal. The writer only knows those in the centre."""
        trip, draft = TripRequest(**state["trip"]), Draft(**state["draft"])
        free_repeats(draft, trip, state.get("results", []))
        wrong_sun(draft)
        add_dinners(draft, trip)
        used = {i.option_id for d in draft.days for i in d.items}
        found = []
        for meal, stop in open_meals(draft, state.get("results", [])):
            spot = {"around_lat": stop["lat"], "around_lon": stop["lon"], "limit": 10}
            res = screen(
                await tools.call("search_places", fixed_args("search_places", trip) | {"category": "food"} | spot)
            )
            if res["status"] != "ok":
                break  # the same service answers all of them
            found.append(res)
            seat(meal, res["items"], used, trip.diet)
        for _, it, why in shut(draft, state.get("results", [])):  # the writer could not move these
            it.note = f"{it.note} Usually {why}, so check before you go.".strip()
        for it in early_check_in(draft):
            it.note = f"Rooms are usually ready from about {ROOM_READY}. Ask the hotel if you can come earlier."
        return {"draft": draft.model_dump(), "results": found}

    async def finish(state: State) -> State:
        trip, notices = TripRequest(**state["trip"]), state.get("notices", [])
        plan = build_plan(
            Draft(**state["draft"]),
            trip,
            state.get("results", []),
            trip.assumptions + notices,
            state["rates"],
            state["review"],
        )
        if state.get("change"):
            # The supervisor chose once, for the first version.
            plan["team"] = state["base"]["plan"].get("team")
            plan |= {"change": state["trip"]["changes"][-1], "differences": differences(state["base"]["plan"], plan)}
        else:
            plan["team"] = {
                "agents": [topic(a).removeprefix("The ") for a in state["agents"]],
                "reason": state.get("reason", ""),
            }
        return {"plan": plan}

    def first(state: State) -> str:
        return "revise" if state.get("change") else "intake"

    def after_intake(state: State) -> str:
        if state["refused"]:
            return END
        return "ask" if state["missing"] else "supervisor"

    def after_revise(state: State) -> list[Send] | str:
        if state["refused"]:
            return END
        return "ask" if state["missing"] else fan_out(state)

    def after_check(ready: str) -> Callable[[State], str]:
        return lambda state: "itinerary" if state["faults"] else ready

    def fan_out(state: State) -> list[Send] | str:
        return [Send(a, state) for a in state["agents"]] or "itinerary"

    g = StateGraph(State)

    def add(name: str, node: Any) -> None:
        step: Any = traced(name, node)
        g.add_node(name, step)

    add("intake", intake)
    add("revise", revise)
    add("ask", ask)
    add("supervisor", supervisor)
    add("flights", specialist("flights", brain.find_flights))
    add("stays", specialist("stays", brain.find_stays))
    add("weather", specialist("weather", weather_work))
    add("activities", specialist("activities", activities_work))
    add("itinerary", itinerary)
    add("costs", costs)
    add("reviewer", reviewer)
    add("meals", meals)
    add("finish", finish)
    g.add_conditional_edges(START, first, ["intake", "revise"])
    g.add_conditional_edges("intake", after_intake, ["ask", "supervisor", END])
    g.add_conditional_edges("ask", first, ["intake", "revise"])
    work = ["flights", "stays", "weather", "activities", "itinerary"]
    g.add_conditional_edges("supervisor", fan_out, work)
    g.add_conditional_edges("revise", after_revise, ["ask", *work, END])
    for name in ("flights", "stays", "weather", "activities"):
        g.add_edge(name, "itinerary")
    g.add_edge("itinerary", "costs")
    g.add_conditional_edges("costs", after_check("reviewer"), ["itinerary", "reviewer"])
    g.add_conditional_edges("reviewer", after_check("meals"), ["itinerary", "meals"])
    g.add_edge("meals", "finish")
    g.add_edge("finish", END)
    return g.compile(checkpointer=checkpointer)


def fixed_args(tool: str, trip: TripRequest) -> dict[str, Any]:
    """Facts the traveller gave. Code supplies them so a model cannot change them."""
    dates = trip.dates()
    if tool == "search_flights":
        back = {"return_date": dates[-1]} if len(dates) > 1 else {}
        return {"depart_date": dates[0], "adults": trip.travellers, "currency": CURRENCY, **back}
    if tool == "search_hotels":
        return {
            "place": trip.place,
            **trip.near,
            "check_in": dates[0],
            "check_out": dates[-1],
            "travellers": trip.travellers,
        }
    if tool == "get_weather":
        return {"place": trip.place, **trip.near, "start_date": dates[0], "end_date": dates[-1]}
    if tool == "search_places":
        diet = {"diet": trip.diet} if trip.diet else {}
        # Two or three stops a day, without visiting anything twice.
        return {"place": trip.place, **trip.near, **diet, "limit": min(max(12, 3 * trip.days), 40)}
    return {}
