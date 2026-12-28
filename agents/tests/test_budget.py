from roamly_agents.budget import cheaper_choices, currencies_to_convert, estimate, work_out
from roamly_agents.models import Day, Draft, Estimates, Item, Ticket, TripRequest

RESULTS = [
    {
        "tool": "search_flights", "status": "ok", "source": "s", "checked_at": "t",
        "items": [{"id": "f1", "airline": "A", "price": 100.1, "currency": "USD"},
                  {"id": "f2", "airline": "B", "price": 80, "currency": "USD"}],
    },
    {
        "tool": "search_hotels", "status": "ok", "source": "s", "checked_at": "t",
        "items": [{"id": "h1", "name": "H", "nights": 2, "total": 200.2, "pay_at_hotel": 0.1, "currency": "EUR"}],
    },
]  # fmt: skip
DRAFT = Draft(summary="", days=[], flight_id="f1", hotel_id="h1")
RATES = {"USD": {"rate": 90.5}, "EUR": {"rate": 100.0}}


def trip(**k) -> TripRequest:
    return TripRequest(on_topic=True, destination_city="Rome", start_date="2027-02-27", days=3, travellers=2, **k)


def test_total_is_the_sum_of_converted_lines():
    t = trip(budget_amount=50000)
    assert currencies_to_convert(t, RESULTS) == ["EUR", "USD"]
    c = work_out(DRAFT, t, RESULTS, RATES)
    assert [line["amount"] for line in c["lines"]] == [9059.05, 20030.0]
    assert c["currency"] == "INR" and c["total"] == 29089.05
    assert c["left"] == 20910.95 and c["left_per_person_per_day"] == 3485.16 and "budget_note" not in c


def test_a_budget_in_another_currency_is_converted_and_explained():
    t = trip(currency="BDT", budget_amount=50000)
    assert currencies_to_convert(t, RESULTS) == ["BDT", "EUR", "USD"]
    c = work_out(DRAFT, t, RESULTS, RATES | {"BDT": {"rate": 0.76}})
    assert c["budget"] == 38000 and c["left"] == 8910.95
    assert c["budget_note"] == "Your budget of 50,000 BDT was converted at 1 BDT = 0.76 INR."
    assert {"rate": 0.76} not in c["rates"]
    c = work_out(DRAFT, t, RESULTS, RATES)
    assert c["budget"] is None and "could not be converted" in c["budget_note"]


def test_cost_without_a_rate_is_named_and_not_counted():
    c = work_out(DRAFT, trip(), RESULTS, {"USD": {"rate": 1}})
    assert c["total"] == 100.1 and c["lines"][1]["amount"] is None
    assert c["missing"] == ["hotel cost, because there is no EUR to INR exchange rate"]


def test_no_exact_decimal_drift():
    c = work_out(DRAFT, trip(), RESULTS, {"USD": {"rate": 1}, "EUR": {"rate": 1}})
    assert c["total"] == 300.4


def test_missing_options_are_listed():
    assert work_out(Draft(summary="", days=[]), trip(), [], {})["missing"] == ["flights", "a hotel"]
    assert work_out(Draft(summary="", days=[]), trip(wants_flights=False, wants_hotel=False), [], {})["missing"] == []


def test_cheaper_choice_only_when_over_budget_and_one_exists():
    rates = {"USD": {"rate": 1}, "EUR": {"rate": 1.1}}
    advice = cheaper_choices(DRAFT, trip(budget_amount=200), RESULTS, rates)
    assert len(advice) == 1 and "flight_id f2" in advice[0]
    assert cheaper_choices(DRAFT, trip(budget_amount=900), RESULTS, rates) == []
    assert cheaper_choices(DRAFT, trip(), RESULTS, {}) == []


def test_guesses_are_added_up_apart_from_the_total():
    thai = trip(local_currency="thb")
    rates = RATES | {"THB": {"rate": 2.75}}
    prices = {"palace": 500, "temple": 0, "museum": 240, "not in the plan": 300}
    guess = Estimates(
        food_per_day=550,
        transport_per_day=110,
        tickets=[Ticket(option_id=k, price=v) for k, v in prices.items()],
    )
    visits = [
        Item(start="09:00", end="10:00", title=k, kind="activity", option_id=k)
        for k in prices
        if k != "not in the plan"
    ]
    draft = DRAFT.model_copy(update={"estimates": guess, "days": [Day(date="2027-02-27", title="", items=visits)]})
    lines = [
        {"label": "Food", "amount": 9100},
        {"label": "Local transport", "amount": 1800},
        {"label": "Entry tickets", "amount": 4100},
    ]
    assert estimate(draft, thai, rates) == {
        "lines": lines,
        "total": 15000,
        "note": "Guessed in THB, at 1 THB = 2.75 INR.",
    }
    assert currencies_to_convert(thai, []) == ["THB"]
    assert estimate(draft, thai, {}) is None and estimate(draft, trip(), rates) is None  # no rate, or no currency
    # Baht prices that are read as dollars would be a fortune, and then there is no ticket line at all.
    dollars = estimate(draft, trip(local_currency="USD"), {"USD": {"rate": 90.5}})
    assert dollars is None or "Entry tickets" not in [line["label"] for line in dollars["lines"]]
    assert work_out(draft, trip(), RESULTS, RATES)["total"] == work_out(DRAFT, trip(), RESULTS, RATES)["total"]
    assert estimate(DRAFT, thai, rates) is None
