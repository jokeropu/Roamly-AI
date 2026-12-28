from roamly_agents.brain import SampleBrain
from roamly_agents.graph import fixed_args
from roamly_agents.models import Day, Draft, Item, TripRequest
from roamly_agents.planning import problems, repair, repeated, too_far

from .conftest import TODAY

TRIP = TripRequest(on_topic=True, destination_city="Rome", origin_city="Oslo", start_date="2027-02-27", days=3)


def item(start: str, end: str, **k: str) -> Item:
    return Item(start=start, end=end, title="x", kind=k.pop("kind", "activity"), **k)  # type: ignore[arg-type]


def days(*first: Item) -> list[Day]:
    ok = item("10:00", "11:00")
    return [Day(date=d, title="t", items=list(first) if i == 0 else [ok]) for i, d in enumerate(TRIP.dates())]


def test_dates_cross_a_month_end():
    assert TRIP.dates() == ["2027-02-27", "2027-02-28", "2027-03-01"]


def test_missing_rejects_past_dates_and_long_trips():
    t = TRIP.model_copy(update={"start_date": "2026-01-01", "days": 40})
    assert t.missing(TODAY) == ["start_date", "days"]
    assert TRIP.model_copy(update={"origin_city": "", "wants_flights": False}).missing(TODAY) == []


def test_good_draft_has_no_problems():
    assert problems(Draft(summary="", days=days(item("09:00", "10:00"), item("10:00", "12:00"))), TRIP, []) == []


def test_problems_are_found_and_repaired():
    bad = Draft(
        summary="", flight_id="nope",
        days=days(item("09:00", "11:00"), item("10:00", "12:00"), item("9am", "10am"), item("15:00", "14:00"))[:2],
    )  # fmt: skip
    found = " ".join(problems(bad, TRIP, []))
    for part in ("exactly these dates", "flight_id must be empty", "overlaps", "HH:MM", "ends before"):
        assert part in found
    fixed = repair(bad, TRIP, [])
    assert [d.date for d in fixed.days] == TRIP.dates() and len(fixed.days[0].items) == 1 and fixed.flight_id == ""


def test_overnight_flight_blocks_the_rest_of_the_day():
    d = Draft(summary="", days=days(item("22:00", "06:00", kind="flight"), item("22:30", "23:00")))
    assert any("overlaps" in p for p in problems(d, TRIP, []))


async def test_sights_food_and_museums_are_always_looked_up(harness):
    class OnlyFood(SampleBrain):
        async def find_activities(self, trip, search, m):
            await search("search_places", {"category": "food"})

    h = harness(brain=OnlyFood())
    await h.run()
    assert [a["category"] for t, a in h.tools.calls if t == "search_places"] == ["food", "sights", "museums"]


def test_a_sight_visited_twice_is_sent_back_but_a_meal_is_not():
    rows = [{"id": "a", "name": "Tower", "category": "sights"}, {"id": "b", "name": "Cafe", "category": "food"}]
    results = [{"tool": "search_places", "status": "ok", "source": "s", "checked_at": "", "items": rows}]
    twice = [item("09:00", "10:00", option_id=k) for k in ("a", "b")] + [
        item("11:00", "12:00", option_id=k) for k in ("a", "b")
    ]
    found = repeated(Draft(summary="", days=days(*twice)), results)
    assert len(found) == 1 and "Tower" in found[0] and "Cafe" not in found[0]
    assert repeated(Draft(summary="", days=days(*twice[:2])), results) == []


async def test_a_long_sample_trip_repeats_no_sights(harness):
    events = await harness().run("14 days in Tokyo from Dhaka starting 2027-03-05")
    day_items = [i for d in events[-1]["data"]["plan"]["days"] for i in d["items"]]
    visits = [i["option_id"] for i in day_items if i["kind"] == "activity"]
    assert len(visits) == len(set(visits)) == 6


def test_place_searches_get_a_rough_position_a_diet_and_enough_places():
    trip = TRIP.model_copy(
        update={"destination_lat": 41.9, "destination_lon": 12.5, "needs": ["Vegetarian food"], "days": 10}
    )
    near = {"near_lat": 41.9, "near_lon": 12.5}
    assert fixed_args("search_places", trip) == {"place": "Rome", **near, "diet": "vegetarian", "limit": 30}
    assert fixed_args("get_weather", trip).items() >= near.items()
    assert fixed_args("search_hotels", trip).items() >= near.items()
    odd = TRIP.model_copy(update={"destination_lat": 412.0})
    assert fixed_args("search_places", odd) == {"place": "Rome", "limit": 12}


async def test_beaches_are_looked_up_when_asked_for(harness):
    class Beach(SampleBrain):
        async def understand(self, *args):
            trip = await super().understand(*args)
            return trip.model_copy(update={"interests": ["Beaches"]})

    h = harness(brain=Beach())
    await h.run()
    assert "beaches" in [a["category"] for t, a in h.tools.calls if t == "search_places"]


def test_far_stops_need_time_between_them():
    rows = [
        {"id": "old", "name": "Se Cathedral", "category": "sights", "lat": 15.504, "lon": 73.912},
        {"id": "town", "name": "Cafe", "category": "food", "lat": 15.499, "lon": 73.828},
        {"id": "sample", "name": "No position", "category": "food"},
    ]
    results = [{"tool": "search_places", "status": "ok", "source": "s", "checked_at": "", "items": rows}]

    def found(*items: Item) -> list[str]:
        return too_far(Draft(summary="", days=days(*items)), results)

    first = item("11:45", "13:00", option_id="old")
    assert "about 9 km" in found(first, item("13:00", "14:00", option_id="town"))[0]
    assert found(first, item("13:30", "14:00", option_id="town")) == []
    # A ride is time to travel, but a meal is not.
    ride, meal = item("13:00", "13:40", kind="transport"), item("13:00", "13:40", kind="meal")
    last = item("13:40", "14:30", option_id="town")
    assert found(first, ride, last) == [] and len(found(first, meal, last)) == 1
    assert found(first, item("13:00", "14:00", option_id="sample")) == []
