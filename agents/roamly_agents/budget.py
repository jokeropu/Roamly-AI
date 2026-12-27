"""Trip costs. Only prices that a service returned are counted, and code does all the arithmetic."""

from decimal import ROUND_HALF_UP, Decimal
from typing import Any

from .models import Draft, TripRequest
from .options import options_by_id

NOT_COUNTED = "Food, local transport and tickets are not included."
Rates = dict[str, dict[str, Any]]


def _round(d: Decimal) -> Decimal:
    return d.quantize(Decimal("0.01"), ROUND_HALF_UP)


def currencies_to_convert(trip: TripRequest, results: list[dict[str, Any]]) -> list[str]:
    options = [*options_by_id(results, "search_flights").values(), *options_by_id(results, "search_hotels").values()]
    return sorted({o["currency"] for o in options} - {trip.currency})


def convert(amount: float, currency: str, trip: TripRequest, rates: Rates) -> Decimal | None:
    """The amount in the trip's currency, or None when there is no exchange rate."""
    value = Decimal(str(amount))
    if currency == trip.currency:
        return _round(value)
    return _round(value * Decimal(str(rates[currency]["rate"]))) if currency in rates else None


def hotel_cost(hotel: dict[str, Any]) -> float:
    return float(Decimal(str(hotel["total"])) + Decimal(str(hotel["pay_at_hotel"])))


def work_out(draft: Draft, trip: TripRequest, results: list[dict[str, Any]], rates: Rates) -> dict[str, Any]:
    flights, hotels = options_by_id(results, "search_flights"), options_by_id(results, "search_hotels")
    flight, hotel = flights.get(draft.flight_id), hotels.get(draft.hotel_id)
    chosen: list[tuple[str, str, float, str]] = []
    missing = []
    if flight:
        chosen.append(("flight", f"Flights, {flight['airline']}", flight["price"], flight["currency"]))
    elif trip.wants_flights:
        missing.append("flights")
    if hotel:
        nights = f"{hotel['nights']} {'night' if hotel['nights'] == 1 else 'nights'}"
        chosen.append(("hotel", f"{hotel['name']}, {nights}", hotel_cost(hotel), hotel["currency"]))
    elif trip.needs_hotel:
        missing.append("a hotel")

    lines, total = [], Decimal(0)
    for kind, label, amount, currency in chosen:
        value = convert(amount, currency, trip, rates)
        if value is None:
            missing.append(f"{kind} cost, because there is no {currency} to {trip.currency} exchange rate")
        else:
            total += value
        lines.append(
            {
                "kind": kind,
                "label": label,
                "amount": None if value is None else float(value),
                "original": None if currency == trip.currency else {"amount": amount, "currency": currency},
            }
        )
    out: dict[str, Any] = {
        "currency": trip.currency,
        "lines": lines,
        "total": float(total),
        "missing": missing,
        "not_counted": NOT_COUNTED,
        "rates": [rates[c] for c in sorted({c for *_, c in chosen}) if c in rates],
        "budget": None,
    }
    if trip.budget_amount:
        left = _round(Decimal(str(trip.budget_amount))) - total
        out |= {
            "budget": trip.budget_amount,
            "left": float(left),
            "left_per_person_per_day": float(_round(max(left, Decimal(0)) / trip.travellers / trip.days)),
        }
    return out


def cheaper_choices(draft: Draft, trip: TripRequest, results: list[dict[str, Any]], rates: Rates) -> list[str]:
    """When the plan is over budget, name the cheapest options that would help."""
    costs = work_out(draft, trip, results, rates)
    if costs["budget"] is None or costs["left"] >= 0:
        return []
    out = []
    for tool, field, price in (
        ("search_flights", "flight_id", lambda o: o["price"]),
        ("search_hotels", "hotel_id", hotel_cost),
    ):
        priced = {
            k: v
            for k, o in options_by_id(results, tool).items()
            if (v := convert(price(o), o["currency"], trip, rates)) is not None
        }
        current = getattr(draft, field)
        if current in priced and priced[best := min(priced, key=lambda k: priced[k])] < priced[current]:
            out.append(
                f"the plan is over budget by {-costs['left']} {trip.currency}: use {field} {best}, which costs less"
            )
    return out
