from roamly_agents.budget import cheaper_choices, currencies_to_convert, work_out
from roamly_agents.models import Draft, TripRequest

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
RATES = {"USD": {"rate": 120.5}, "EUR": {"rate": 131.33}}


def trip(**k) -> TripRequest:
    return TripRequest(on_topic=True, destination_city="Rome", start_date="2027-02-27", days=3, travellers=2, **k)


def test_total_is_the_sum_of_converted_lines():
    t = trip(currency="BDT", budget_amount=50000)
    assert currencies_to_convert(t, RESULTS) == ["EUR", "USD"]
    c = work_out(DRAFT, t, RESULTS, RATES)
    assert [line["amount"] for line in c["lines"]] == [12062.05, 26305.40]
    assert c["total"] == 38367.45 and c["left"] == 11632.55 and c["left_per_person_per_day"] == 1938.76


def test_cost_without_a_rate_is_named_and_not_counted():
    c = work_out(DRAFT, trip(), RESULTS, {})
    assert c["total"] == 100.1 and c["lines"][1]["amount"] is None
    assert c["missing"] == ["hotel cost, because there is no EUR to USD exchange rate"]


def test_no_exact_decimal_drift():
    c = work_out(DRAFT, trip(currency="EUR"), RESULTS, {"USD": {"rate": 1}})
    assert c["total"] == 300.4


def test_missing_options_are_listed():
    assert work_out(Draft(summary="", days=[]), trip(), [], {})["missing"] == ["flights", "a hotel"]
    assert work_out(Draft(summary="", days=[]), trip(wants_flights=False, wants_hotel=False), [], {})["missing"] == []


def test_cheaper_choice_only_when_over_budget_and_one_exists():
    over = trip(currency="USD", budget_amount=200)
    advice = cheaper_choices(DRAFT, over, RESULTS, {"EUR": {"rate": 1.1}})
    assert len(advice) == 1 and "flight_id f2" in advice[0]
    assert cheaper_choices(DRAFT, trip(budget_amount=900), RESULTS, {"EUR": {"rate": 1.1}}) == []
    assert cheaper_choices(DRAFT, trip(), RESULTS, {}) == []
