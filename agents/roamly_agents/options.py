"""Reading what the travel tools returned."""

from typing import Any

BRIEF = {
    "search_flights": (
        "id",
        "airline",
        "from",
        "to",
        "depart_at",
        "arrive_at",
        "minutes",
        "stops",
        "price",
        "currency",
    ),
    "search_hotels": (
        "id",
        "name",
        "address",
        "stars",
        "rating",
        "board",
        "refundable",
        "nights",
        "total",
        "pay_at_hotel",
        "currency",
    ),
    "search_places": (
        "id",
        "name",
        "category",
        "address",
        "about",
        "diet",
        "closed_on",
        "opens",
        "last_entry",
        "lat",
        "lon",
    ),
    "search_web": ("id", "title", "excerpt"),
    "get_weather": ("date", "kind", "min_c", "max_c", "rain_chance", "rain_mm"),
}


def options_by_id(results: list[dict[str, Any]], tool: str) -> dict[str, dict[str, Any]]:
    return {
        item["id"]: item | {"source": r["source"], "source_url": r.get("source_url", ""), "checked_at": r["checked_at"]}
        for r in results
        if r["tool"] == tool and r["status"] == "ok"
        for item in r["items"]
    }


def brief(result: dict[str, Any]) -> dict[str, Any]:
    """Only what a model needs to choose, which keeps prompts small."""
    keep = BRIEF.get(result["tool"], ())
    out: dict[str, Any] = {"tool": result["tool"], "status": result["status"]}
    if result.get("reason"):
        out["reason"] = result["reason"]
    items = [{k: i[k] for k in keep if k in i} for i in result["items"]]
    for i in items:
        for k in ("lat", "lon"):
            if k in i:
                i[k] = round(i[k], 3)  # about 100 metres, enough to group stops
    return out | {"items": items}
