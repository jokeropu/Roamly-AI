"""Plain-code checks and assembly. Nothing here calls a model."""

import datetime as dt
import re
from typing import Any

from .models import Day, Draft, TripRequest

_TIME = re.compile(r"([01]\d|2[0-3]):[0-5]\d")

QUESTIONS = {
    "destination": "which city would you like to visit",
    "start_date": "what date does the trip start",
    "days": "how many days will it last (1 to 14)",
    "origin": "which city will you leave from, or do you not need flights",
}


def question_text(missing: list[str]) -> str:
    parts = [QUESTIONS[m] for m in missing]
    joined = parts[0] if len(parts) == 1 else ", ".join(parts[:-1]) + ", and " + parts[-1]
    return "To plan this trip I need to know: " + joined + "?"


def options_by_id(results: list[dict[str, Any]], tool: str) -> dict[str, dict[str, Any]]:
    return {
        item["id"]: item | {"source": r["source"], "source_url": r.get("source_url", ""), "checked_at": r["checked_at"]}
        for r in results
        if r["tool"] == tool and r["status"] == "ok"
        for item in r["items"]
    }


def problems(draft: Draft, trip: TripRequest, results: list[dict[str, Any]]) -> list[str]:
    """Everything wrong with a draft, in words the itinerary writer can act on."""
    out = []
    flights, places = options_by_id(results, "search_flights"), options_by_id(results, "search_places")
    pages = options_by_id(results, "search_web")
    want = trip.dates()
    if [d.date for d in draft.days] != want:
        out.append(f"days must be exactly these dates in order: {', '.join(want)}")
    if flights and draft.flight_id not in flights:
        out.append("flight_id must be the ID of one of the flight options")
    if not flights and draft.flight_id:
        out.append("flight_id must be empty because there are no flight options")
    for day in draft.days:
        if not day.items:
            out.append(f"{day.date} has no items")
        previous_end = "00:00"
        for it in day.items:
            if not _TIME.fullmatch(it.start) or not _TIME.fullmatch(it.end):
                out.append(f"{day.date}: '{it.title}' needs times written as HH:MM")
                continue
            if it.kind != "flight" and it.end <= it.start:
                out.append(f"{day.date}: '{it.title}' ends before it starts")
            if it.start < previous_end:
                out.append(f"{day.date}: '{it.title}' overlaps the item before it")
            # An overnight flight can land the next day, so it blocks the rest of this one.
            previous_end = it.end if it.end > it.start else "23:59"
            if it.option_id and it.option_id not in places and it.option_id not in flights:
                out.append(f"{day.date}: option_id {it.option_id} does not exist")
    out += [f"source_id {t.source_id} does not exist" for t in draft.tips if t.source_id and t.source_id not in pages]
    return out


def repair(draft: Draft, trip: TripRequest, results: list[dict[str, Any]]) -> Draft:
    """Make a draft safe when the writer could not fix it: drop bad references, never invent."""
    flights, places = options_by_id(results, "search_flights"), options_by_id(results, "search_places")
    pages = options_by_id(results, "search_web")
    d = draft.model_copy(deep=True)
    if d.flight_id not in flights:
        d.flight_id = min(flights, key=lambda k: flights[k]["price"]) if flights else ""
    found = {day.date: day for day in d.days}
    d.days = [found.get(date) or Day(date=date, title="Free day", items=[]) for date in trip.dates()]
    for day in d.days:
        kept, previous_end = [], "00:00"
        for it in sorted(day.items, key=lambda i: i.start):
            valid = _TIME.fullmatch(it.start) and _TIME.fullmatch(it.end)
            if not valid or it.start < previous_end or (it.kind != "flight" and it.end <= it.start):
                continue
            if it.option_id not in places and it.option_id not in flights:
                it.option_id = ""
            previous_end = it.end if it.end > it.start else "23:59"
            kept.append(it)
        day.items = kept
    for tip in d.tips:
        if tip.source_id not in pages:
            tip.source_id = ""
    return d


def build_plan(draft: Draft, trip: TripRequest, results: list[dict[str, Any]], notices: list[str]) -> dict[str, Any]:
    """Join the draft with the looked-up facts. Prices and names come from tools, not from the model."""
    flights, places = options_by_id(results, "search_flights"), options_by_id(results, "search_places")
    pages = options_by_id(results, "search_web")
    weather = {d["date"]: d for r in results if r["tool"] == "get_weather" and r["status"] == "ok" for d in r["items"]}
    days = []
    for day in draft.days:
        items = []
        for it in day.items:
            row = it.model_dump()
            row["place"] = places.get(it.option_id)
            row["checked"] = it.option_id in places or it.option_id in flights
            items.append(row)
        days.append({"date": day.date, "title": day.title, "items": items, "weather": weather.get(day.date)})
    sources: dict[str, dict[str, Any]] = {}
    for r in results:
        if r["status"] == "ok":
            sources[r["source"]] = {
                "name": r["source"],
                "url": r.get("source_url", ""),
                "checked_at": max(r["checked_at"], sources.get(r["source"], {}).get("checked_at", "")),
            }
    chosen = flights.get(draft.flight_id)
    return {
        "request": trip.model_dump(),
        "title": f"{trip.days} {'day' if trip.days == 1 else 'days'} in {trip.destination_city}",
        "summary": draft.summary,
        "flight": chosen,
        "other_flights": [f for k, f in flights.items() if k != draft.flight_id],
        "days": days,
        "tips": [{"text": t.text, "page": pages.get(t.source_id)} for t in draft.tips],
        "sources": list(sources.values()),
        "notices": list(dict.fromkeys(notices)),
        "sample": any(r.get("sample") for r in results),
        "created_at": dt.datetime.now(dt.UTC).isoformat(),
    }
