"""Trip costs. Only prices that a service returned are counted, and code does all the arithmetic."""

from decimal import ROUND_HALF_UP, Decimal
from typing import Any

from .models import CURRENCY, Draft, TripRequest
from .options import options_by_id

# Guesses outside these limits, in rupees for one person, are mistakes.
LIMITS = {"food_per_day": (100, 25_000), "transport_per_day": (20, 25_000), "ticket": (10, 15_000)}
NOT_COUNTED = "Food, local transport and tickets are not included."
Rates = dict[str, dict[str, Any]]


def _round(d: Decimal) -> Decimal:
    return d.quantize(Decimal("0.01"), ROUND_HALF_UP)


def currencies_to_convert(trip: TripRequest, results: list[dict[str, Any]]) -> list[str]:
    options = [*options_by_id(results, "search_flights").values(), *options_by_id(results, "search_hotels").values()]
    budget = {trip.currency} if trip.budget_amount else set()
    local = {trip.local_currency} if trip.local_currency else set()
    return sorted(({o["currency"] for o in options} | budget | local) - {CURRENCY})


def convert(amount: float, currency: str, rates: Rates) -> Decimal | None:
    """The amount in the currency that is shown, or None when there is no exchange rate."""
    value = Decimal(str(amount))
    if currency == CURRENCY:
        return _round(value)
    return _round(value * Decimal(str(rates[currency]["rate"]))) if currency in rates else None


def hotel_cost(hotel: dict[str, Any]) -> float:
    return float(Decimal(str(hotel["total"])) + Decimal(str(hotel["pay_at_hotel"])))


def estimate(draft: Draft, trip: TripRequest, rates: Rates) -> dict[str, Any] | None:
    """What the writer guesses for the costs that nobody looked up. Code converts, multiplies and adds.

    A model knows prices in local money, and it kept writing those whatever currency it was asked for or named. So the
    currency comes from the trip, and one absurd amount removes its whole line."""
    guess, visited = draft.estimates, {i.option_id for d in draft.days for i in d.items}

    def sane(amount: int, limit: str) -> float | None:
        low, high = LIMITS[limit]
        rupees = float(convert(amount, trip.local_currency, rates) or 0)
        return rupees if not amount or low <= rupees <= high else None

    prices = [
        sane(p, "ticket") for p in {t.option_id: t.price for t in guess.tickets if t.option_id in visited}.values()
    ]
    each = {
        "Food": (sane(guess.food_per_day, "food_per_day") or 0) * trip.days,
        "Local transport": (sane(guess.transport_per_day, "transport_per_day") or 0) * trip.days,
        "Entry tickets": 0 if None in prices else sum(p or 0 for p in prices),
    }
    amounts = {label: int(round(amount * trip.travellers, -2)) for label, amount in each.items()}
    lines = [{"label": label, "amount": amount} for label, amount in amounts.items() if amount]
    if not lines:
        return None
    rate = rates.get(trip.local_currency)
    note = (
        f"Guessed in {trip.local_currency}, at 1 {trip.local_currency} = {rate['rate']:.6g} {CURRENCY}." if rate else ""
    )
    return {"lines": lines, "total": sum(line["amount"] for line in lines), "note": note}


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
        value = convert(amount, currency, rates)
        if value is None:
            missing.append(f"{kind} cost, because there is no {currency} to {CURRENCY} exchange rate")
        else:
            total += value
        lines.append(
            {
                "kind": kind,
                "label": label,
                "amount": None if value is None else float(value),
                "original": None if currency == CURRENCY else {"amount": amount, "currency": currency},
            }
        )
    out: dict[str, Any] = {
        "currency": CURRENCY,
        "lines": lines,
        "total": float(total),
        "missing": missing,
        "not_counted": NOT_COUNTED,
        "rates": [
            rates[c] for c in sorted({o["currency"] for o in [*flights.values(), *hotels.values()]}) if c in rates
        ],
        "budget": None,
        "estimate": estimate(draft, trip, rates),
    }
    if trip.budget_amount and trip.currency != CURRENCY:
        # Kept apart from the rates, because a shared plan shows those and must not tell anything about the budget.
        given = f"Your budget of {trip.budget_amount:,.10g} {trip.currency}"
        rate = rates.get(trip.currency)
        out["budget_note"] = (
            f"{given} was converted at 1 {trip.currency} = {rate['rate']:.6g} {CURRENCY}."
            if rate
            else f"{given} could not be converted to {CURRENCY}, so the costs are not compared with it."
        )
    budget = convert(trip.budget_amount, trip.currency, rates)
    if trip.budget_amount and budget is not None:
        left = budget - total
        out |= {
            "budget": float(budget),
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
            if (v := convert(price(o), o["currency"], rates)) is not None
        }
        current = getattr(draft, field)
        if current in priced and priced[best := min(priced, key=lambda k: priced[k])] < priced[current]:
            out.append(f"the plan is over budget by {-costs['left']} {CURRENCY}: use {field} {best}, which costs less")
    return out
