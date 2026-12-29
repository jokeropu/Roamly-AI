import datetime as dt
from typing import Any

import pytest

from roamly_agents.brain import SampleBrain
from roamly_agents.graph import fixed_args
from roamly_agents.models import Day, Draft, Item, PlaceHours, TripRequest
from roamly_agents.planning import (
    add_dinners,
    clashes,
    early_check_in,
    faults,
    free_repeats,
    idle_morning,
    keep_dry,
    left_out,
    lost_hours,
    no_lunch,
    open_days,
    open_meals,
    problems,
    repair,
    repeated,
    seat,
    shut,
    split_sights,
    too_far,
    wet_days,
    wrong_sun,
)

from .conftest import TODAY, FakeTools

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


@pytest.mark.parametrize(("interest", "category"), [("Beaches", "beaches"), ("street markets", "shopping")])
async def test_places_that_were_asked_for_are_looked_up(harness, interest, category):
    class Likes(SampleBrain):
        async def understand(self, *args):
            trip = await super().understand(*args)
            return trip.model_copy(update={"interests": [interest]})

    h = harness(brain=Likes())
    await h.run()
    assert category in [a["category"] for t, a in h.tools.calls if t == "search_places"]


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


def test_open_meals_get_a_restaurant_by_the_stop_before_them():
    rows = [{"id": "old", "name": "Se Cathedral", "category": "sights", "lat": 15.504, "lon": 73.912}]
    results = [{"tool": "search_places", "status": "ok", "source": "s", "checked_at": "", "items": rows}]
    lunch, hotel, cruise = (item("13:00", "14:00", kind="meal") for _ in range(3))
    lunch.title, hotel.title, cruise.title = "Lunch nearby", "Dinner near the hotel", "Dinner cruise"
    d = Draft(summary="", days=days(item("10:00", "12:00", option_id="old"), lunch, hotel, cruise))
    assert [(m.title, stop["id"]) for m, stop in open_meals(d, results)] == [("Lunch nearby", "old")]

    near = [{"id": "a", "name": "Grill"}, {"id": "b", "name": "Green", "diet": "vegetarian"}]
    used: set[str] = set()
    seat(lunch, near, used, "vegetarian")
    assert lunch.title == "Lunch at Green" and "Listed" in lunch.note
    again = item("19:00", "20:00", kind="meal")
    again.title = "dinner"
    seat(again, near, used, "vegetarian")
    assert again.title == "Dinner at Grill" and "Check" in again.note and used == {"a", "b"}


async def test_a_plan_names_restaurants_that_the_writer_left_open(harness):
    class Open(SampleBrain):
        async def write(self, *args):
            draft = await super().write(*args)
            for i in (i for d in draft.days for i in d.items if i.kind == "meal"):
                i.option_id, i.title = "", "Lunch nearby"
            return draft

    class Placed(FakeTools):
        async def call(self, tool, args):
            res = await super().call(tool, args)
            if tool == "search_places":
                for i in res["items"]:
                    i |= {"lat": 35.6, "lon": 139.7}
            return res

    h = harness(brain=Open(), tools=Placed())
    plan = (await h.run())[-1]["data"]["plan"]
    meals = [i for d in plan["days"] for i in d["items"] if i["kind"] == "meal"]
    assert [i["title"][:9] for i in meals] == ["Lunch at ", "Dinner at", "Lunch at ", "Dinner ne", "Lunch nea"]
    # The stand-in only knows three restaurants, and none is used twice.
    assert sum(i["checked"] for i in meals) == 3 and sum("around_lat" in a for _, a in h.tools.calls) == 5


def test_a_missing_dinner_is_added_except_on_the_last_day():
    def dinners(*first: Item, change: str = "") -> list[list[str]]:
        d = Draft(summary="", days=days(*first))
        add_dinners(d, TRIP.model_copy(update={"changes": [change] if change else []}))
        return [[f"{i.start}-{i.end}" for i in day.items if i.kind == "meal"] for day in d.days]

    assert dinners(item("16:00", "20:00")) == [["20:15-21:45"], ["19:00-20:30"], []]
    assert dinners(item("18:00", "19:00", kind="meal"))[0] == ["18:00-19:00"]
    assert dinners(item("16:50", "18:00", kind="meal"), item("18:00", "19:00"))[0] == ["16:50-18:00"]
    assert dinners(item("20:00", "23:00", kind="flight"))[0] == []
    assert dinners(item("16:00", "18:00"), change="No dinners please") == [[], [], []]


async def test_a_closed_place_is_moved_or_marked(harness):
    asked = []

    class Closed(SampleBrain):
        async def opening_hours(self, trip, places, m):
            asked.append([p["id"] for p in places])
            return [
                PlaceHours(id="pl_sights0", closed_on=["Friday"]),
                PlaceHours(id="pl_sights1", last_entry="13:00", opens="08:30"),
            ]

        async def write(self, trip, results, previous, faults, m):
            self.told = faults
            return await super().write(trip, results, previous, faults, m)

    brain = Closed()  # the first day of the trip, 5 March 2027, is a Friday
    plan = (await harness(brain=brain).run())[-1]["data"]["plan"]
    assert "pl_sights0" in asked[0] and not any("food" in i for i in asked[0])
    assert "'P0' at 09:30 is usually closed on Fridays" in brain.told[0]
    assert "'P1' at 14:30 is usually closed to new visitors after 13:00" in brain.told[1]
    # This writer never listens, so the traveller is told instead.
    assert plan["days"][0]["items"][0]["note"] == "Usually closed on Fridays, so check before you go."
    assert plan["days"][0]["items"][2]["note"] == "Usually closed to new visitors after 13:00, so check before you go."


async def test_a_sight_that_is_shut_for_years_is_never_offered(harness):
    class Shut(SampleBrain):
        async def opening_hours(self, trip, places, m):
            return [PlaceHours(id="pl_sights0", no_visitors=True)]

    plan = (await harness(brain=Shut()).run())[-1]["data"]["plan"]
    used = {i["option_id"] for d in plan["days"] for i in d["items"]}
    assert "pl_sights0" not in used and "pl_sights1" in used


async def test_a_plan_is_made_when_opening_hours_are_unknown(harness):
    class Fails(SampleBrain):
        async def opening_hours(self, *_):
            raise RuntimeError("busy")

    plan = (await harness(brain=Fails()).run())[-1]["data"]["plan"]
    assert plan["days"][0]["items"][0]["checked"] and not any("stopped early" in n for n in plan["notices"])


def test_the_first_meal_is_near_the_hotel():
    base = {"status": "ok", "source": "s", "checked_at": ""}
    hotel = {"id": "h", "name": "Inn", "lat": 41.0, "lon": 28.9}
    dinner = item("20:00", "21:00", kind="meal")
    dinner.title = "Dinner nearby"
    d = Draft(summary="", hotel_id="h", days=days(dinner))
    assert open_meals(d, [base | {"tool": "search_hotels", "items": [hotel]}])[0][1]["name"] == "Inn"
    assert open_meals(d, []) == [] and shut(d, []) == []


@pytest.mark.parametrize(
    ("needs", "interests", "diet"),
    [
        ([], ["gardens", "vegetarian food"], "vegetarian"),
        (["Diet: pure veg"], [], "vegetarian"),
        ([], ["non-veg street food"], ""),
        (["not vegetarian"], ["history"], ""),
        (["vegetarian"], ["vegan cafes"], "vegan"),
        ([], ["halal food"], "halal"),
        ([], ["Jain temples"], ""),
        (["Jain food"], [], "vegetarian"),
    ],
)
def test_a_diet_counts_wherever_the_model_files_it(needs, interests, diet):
    assert TRIP.model_copy(update={"needs": needs, "interests": interests}).diet == diet


def test_a_vegetarian_is_not_sent_to_a_seafood_restaurant():
    fish = {"id": "f", "name": "TungLok Seafood", "category": "food"}
    meal = item("12:30", "14:00", kind="meal")
    meal.title = "Lunch nearby"
    seat(meal, [fish], set(), "vegetarian")
    assert meal.title == "Lunch nearby" and meal.note == "Look for a place with vegetarian dishes."
    seat(meal, [fish], set(), "")
    assert meal.title == "Lunch at TungLok Seafood"
    assert not clashes(fish | {"diet": "vegetarian"}, "vegetarian")

    results = [{"tool": "search_places", "status": "ok", "source": "s", "checked_at": "", "items": [fish]}]
    trip = TRIP.model_copy(update={"interests": ["vegetarian food"]})
    d = Draft(summary="", days=days(meal))
    assert any("does not suit a vegetarian" in p for p in problems(d, trip, results))
    fixed = repair(d, trip, results).days[0].items[0]
    assert (fixed.title, fixed.option_id) == ("Lunch nearby", "")


def test_a_flight_that_lands_earlier_for_the_same_price_is_preferred():
    def flight(key: str, lands: str, price: float, stops: int = 0) -> dict:
        return {"id": key, "arrive_at": f"2027-02-27 {lands}", "price": price, "stops": stops, "currency": "INR"}

    rows = [
        flight("evening", "21:55", 62702),
        flight("morning", "09:20", 62702),
        flight("dear", "08:00", 67742),
        flight("stops", "07:00", 60000, stops=1),
        flight("night", "03:00", 50000),
        flight("unknown", "", 50000),
    ]
    results = [{"tool": "search_flights", "status": "ok", "source": "s", "checked_at": "", "items": rows}]
    advice = lost_hours(Draft(summary="", days=[], flight_id="evening"), TRIP, results)
    assert len(advice) == 1 and "flight_id morning" in advice[0]
    assert lost_hours(Draft(summary="", days=[], flight_id="morning"), TRIP, results) == []
    asked = TRIP.model_copy(update={"changes": ["Take the evening flight"]})
    assert lost_hours(Draft(summary="", days=[], flight_id="evening"), asked, results) == []


def test_neighbouring_sights_are_kept_together():
    def place(name: str, category: str, lat: float, lon: float) -> dict:
        return {"id": name, "name": name, "category": category, "lat": lat, "lon": lon}

    rows = [
        place("palace", "sights", 13.7501, 100.4920),
        place("temple", "sights", 13.7514, 100.4928),  # on the palace grounds
        place("museum", "museums", 13.7512, 100.4922),
        place("lunch", "food", 13.7587, 100.4994),
        place("far", "sights", 13.7437, 100.4889),
    ]
    results = [{"tool": "search_places", "status": "ok", "source": "s", "checked_at": "", "items": rows}]

    def found(*ids: str) -> list[str]:
        items = [
            item(f"{9 + n:02}:00", f"{9 + n:02}:45", option_id=k, kind="meal" if k == "lunch" else "activity")
            for n, k in enumerate(ids)
        ]
        return split_sights(Draft(summary="", days=days(*items)), results)

    assert len(found("palace", "lunch", "temple")) == 1 and len(found("palace", "far", "temple")) == 1
    assert found("palace", "temple", "lunch", "far") == [] and found("palace", "museum", "temple", "lunch") == []


def test_a_check_in_before_rooms_are_ready_is_sent_back():
    def early(start: str, end: str, title: str) -> bool:
        stop = item(start, end, kind="rest")
        stop.title = title
        d = Draft(summary="", days=days(stop))
        assert bool(early_check_in(d)) == bool(faults(d, TRIP, [], {})[1])
        return bool(early_check_in(d))

    assert early("06:30", "09:30", "Hotel Check-in and Rest") and early("08:00", "09:00", "Check in at the inn")
    assert not early("14:00", "15:00", "Hotel check-in") and not early("08:00", "09:00", "Leave your bags at the hotel")
    assert not early("07:00", "09:00", "Airport check-in")


async def test_an_early_check_in_that_stays_gets_a_note(harness):
    class Early(SampleBrain):
        async def write(self, *args):
            draft = await super().write(*args)
            draft.days[0].items.insert(0, item("06:30", "09:00", kind="rest"))
            draft.days[0].items[0].title = "Hotel check-in"
            return draft

    plan = (await harness(brain=Early()).run())[-1]["data"]["plan"]
    assert plan["days"][0]["items"][0]["note"].startswith("Rooms are usually ready from about 14:00")


def test_a_market_is_only_visited_on_the_days_in_its_name():
    assert open_days("Chatuchak Weekend Market") == ["Weekend", "Saturday", "Sunday"]
    assert open_days("Saturday and Sunday Bazaar") == ["Saturday", "Sunday"]
    assert open_days("Friday Mosque") == open_days("Grand Bazaar") == []
    rows = [{"id": "m", "name": "Sunday Market", "category": "markets"}]
    results = [{"tool": "search_places", "status": "ok", "source": "s", "checked_at": "", "items": rows}]
    visit = item("10:00", "11:00", option_id="m")
    first_day = shut(Draft(summary="", days=days(visit)), results)  # a Saturday
    assert [why for _, _, why in first_day] == ["closed on Saturdays"]


@pytest.mark.parametrize(
    ("hours", "start", "why"),
    [
        ({"opens": "08:30", "last_entry": "15:30"}, "16:00", "closed to new visitors after 15:30"),
        ({"opens": "08:30", "last_entry": "15:30"}, "15:30", None),
        ({"opens": "17:00", "last_entry": "00:30"}, "20:00", None),
        ({"opens": "17:00"}, "10:00", "closed until 17:00"),
        ({"opens": "early", "last_entry": "3 PM"}, "16:00", None),
    ],
)
def test_visits_outside_opening_hours_are_found(hours, start, why):
    rows = [{"id": "p", "name": "Palace", "category": "sights", **hours}]
    results = [{"tool": "search_places", "status": "ok", "source": "s", "checked_at": "", "items": rows}]
    found = shut(Draft(summary="", days=days(item(start, "22:00", option_id="p"))), results)
    assert [w for _, _, w in found] == ([why] if why else [])


def test_a_day_of_sights_without_lunch_is_sent_back():
    rows = [{"id": "p", "name": "Palace", "category": "sights"}]
    results = [{"tool": "search_places", "status": "ok", "source": "s", "checked_at": "", "items": rows}]

    def found(*items: Item, change: str = "") -> list[str]:
        trip = TRIP.model_copy(update={"changes": [change]})
        return no_lunch(Draft(summary="", days=days(*items)), trip, results)

    rest, sight = item("06:00", "14:00", kind="rest"), item("15:00", "17:00", option_id="p")
    lunch = item("12:00", "13:00", kind="meal")
    assert len(found(rest, sight)) == 1 and found(lunch, sight) == [] and found(sight) == []
    assert found(rest, sight, change="No restaurants please") == []


def test_a_plan_without_the_market_that_was_asked_for_is_sent_back():
    rows = [
        {"id": "a", "name": "Riverside Mall", "category": "shopping"},
        {"id": "b", "name": "Sampeng Lane Market", "category": "shopping"},
        {"id": "c", "name": "Wednesday Market", "category": "shopping"},  # not on the days of this trip
    ]
    results = [{"tool": "search_places", "status": "ok", "source": "s", "checked_at": "", "items": rows}]

    def found(visit: str, likes: str = "temples and markets", change: str = "", rows: list = results) -> list[str]:
        trip = TRIP.model_copy(update={"interests": [likes], "changes": [change]})
        return left_out(Draft(summary="", days=days(item("10:00", "11:00", option_id=visit))), trip, rows)

    assert len(found("a")) == 1 and "Sampeng Lane Market (b)" in found("a")[0] and "(c)" not in found("a")[0]
    assert found("b") == [] and found("a", likes="temples") == [] and found("a", change="Skip the markets") == []
    assert found("a", rows=[]) == []


def test_a_first_morning_of_waiting_is_sent_back():
    rows = [{"id": "p", "name": "Palace", "category": "sights"}]
    results = [{"tool": "search_places", "status": "ok", "source": "s", "checked_at": "", "items": rows}]

    def found(*items: Item, **k: list[str]) -> list[str]:
        return idle_morning(Draft(summary="", days=days(*items)), TRIP.model_copy(update=k), results)

    bags, lunch = item("06:00", "11:00", kind="rest"), item("11:00", "12:30", kind="meal")
    room, late = item("12:30", "14:00", kind="rest"), item("15:20", "16:50", option_id="p")
    assert len(found(bags, lunch, room, late)) == 1
    assert found(bags, lunch, room, late, needs=["a slow pace"]) == []
    assert len(found(bags, lunch, room, late, interests=["good restaurants"])) == 1
    assert found(item("06:00", "09:00", kind="rest"), item("09:00", "11:00", option_id="p"), lunch, room) == []
    assert found(item("13:00", "14:00", kind="rest"), late) == []


def test_a_second_visit_becomes_free_time():
    rows = [
        {"id": "a", "name": "Tower", "category": "sights"},
        {"id": "b", "name": "Cafe", "category": "food"},
    ]
    results = [{"tool": "search_places", "status": "ok", "source": "s", "checked_at": "", "items": rows}]

    def after(change: str = "") -> list[str]:
        visits = [item(f"{h}:00", f"{h}:45", option_id=k) for h, k in ((10, "a"), (12, "b"), (14, "a"), (18, "b"))]
        d = Draft(summary="", days=days(*visits))
        free_repeats(d, TRIP.model_copy(update={"changes": [change]}), results)
        assert repeated(d, results) == [] or change
        return [i.title if not i.option_id else i.option_id for i in d.days[0].items]

    assert after() == ["a", "b", "Free time", "b"]
    assert after("See the tower again at night") == ["a", "b", "a", "b"]


async def test_a_writer_that_repeats_sights_cannot_get_them_into_the_plan(harness):
    class Repeats(SampleBrain):
        async def write(self, *args):
            draft = await super().write(*args)
            for day in draft.days[1:]:
                day.items = [i.model_copy() for i in draft.days[0].items]
            return draft

    plan = (await harness(brain=Repeats()).run())[-1]["data"]["plan"]
    sights = [
        i["option_id"] for d in plan["days"] for i in d["items"] if i["place"] and i["place"]["category"] != "food"
    ]
    assert sights and len(sights) == len(set(sights))


def test_outdoor_sights_change_places_with_a_museum_when_rain_is_likely():
    rows = [
        {"id": "park", "name": "Park", "category": "sights"},
        {"id": "museum", "name": "Museum", "category": "museums"},
    ]
    base = {"status": "ok", "source": "s", "checked_at": ""}
    first, second, _ = TRIP.dates()

    def found(chance: int, on_first: str) -> list[str]:
        weather = [{"date": first, "rain_chance": chance}, {"date": second, "rain_chance": None}]
        results = [base | {"tool": "search_places", "items": rows}, base | {"tool": "get_weather", "items": weather}]
        d = Draft(summary="", days=days(item("10:00", "12:00", option_id=on_first)))
        d.days[1].items = [item("10:00", "12:00", option_id="museum" if on_first == "park" else "park")]
        return wet_days(d, results)

    assert len(found(80, "park")) == 1 and first in found(80, "park")[0] and second in found(80, "park")[0]
    assert found(20, "park") == [] and found(80, "museum") == []


def test_a_museum_moves_to_the_rainy_day():
    trip = TRIP.model_copy(update={"days": 4})
    dates = trip.dates()
    rows = [
        {"id": "park", "name": "Park", "category": "nature"},
        {"id": "museum", "name": "Museum", "category": "museums"},
    ]
    base = {"status": "ok", "source": "s", "checked_at": ""}

    def moved(wet: int, dry: int, trip: TripRequest = trip, **hours: Any) -> tuple[bool, list[Day]]:
        weather = [{"date": dates[wet], "rain_chance": 80}]
        places = [rows[0], rows[1] | hours]
        results = [base | {"tool": "search_places", "items": places}, base | {"tool": "get_weather", "items": weather}]
        plan = [Day(date=d, title="Other", items=[item("09:00", "09:30")]) for d in dates]
        plan[wet].title, plan[dry].title = "Out in the Park", "Art"
        plan[wet].items.append(item("10:00", "12:00", option_id="park", note="Bring an umbrella"))
        plan[dry].items.append(item("14:00", "16:00", option_id="museum", note="Great paintings"))
        d = Draft(summary="", days=plan)
        return keep_dry(d, trip, results), d.days

    ok, plan = moved(1, 2)  # two whole days change places
    assert ok and [d.date for d in plan] == dates and (plan[1].title, plan[2].title) == ("Art", "Out in the Park")
    assert (plan[1].items[1].option_id, plan[1].items[1].start) == ("museum", "14:00")
    assert (plan[1].items[1].note, plan[2].items[1].note) == ("Great paintings", "")

    ok, plan = moved(3, 1)  # the last day keeps its times
    assert ok and (plan[3].items[1].option_id, plan[3].items[1].start) == ("museum", "10:00")
    assert plan[3].title == "Out in the Museum" and plan[1].items[1].option_id == "park"

    closed = f"{dt.date.fromisoformat(dates[1]):%A}"
    assert not moved(1, 2, closed_on=[closed])[0]
    assert not moved(1, 2, trip.model_copy(update={"changes": ["museum on Monday"]}))[0]
    assert not moved(1, 2, trip.model_copy(update={"interests": ["a museum on the third day"]}))[0]


def test_a_trip_that_only_lacks_a_place_is_known():
    def lacks(**k: Any) -> bool:
        return TripRequest(on_topic=False, **k).only_lacks_a_place

    assert lacks(days=4, start_date="2027-02-27", origin_city="Dhaka") and lacks(days=4, origin_city="Dhaka")
    assert not lacks(days=4) and not lacks()
    assert not lacks(days=4, origin_city="Dhaka", harmful=True)
    assert not lacks(days=4, origin_city="Dhaka", destination_city="Paris")


@pytest.mark.parametrize(
    ("title", "place"),
    [("Return to Hotel", "Inn"), ("Return to Kathmandu", "Inn"), ("Travel", "Temple"), ("Coffee break", "Temple")],
)
def test_dinner_after_going_back_is_near_the_hotel(title, place):
    base = {"status": "ok", "source": "s", "checked_at": ""}
    temple = {"id": "t", "name": "Temple", "category": "sights", "lat": 27.67, "lon": 85.43}
    inn = {"id": "h", "name": "Inn", "lat": 27.71, "lon": 85.31}
    results = [base | {"tool": "search_places", "items": [temple]}, base | {"tool": "search_hotels", "items": [inn]}]
    back, dinner = item("17:00", "18:00", kind="transport"), item("19:00", "20:00", kind="meal")
    back.title, dinner.title = title, "Dinner nearby"
    d = Draft(summary="", hotel_id="h", days=days(item("14:00", "16:00", option_id="t"), back, dinner))
    assert [p["name"] for _, p in open_meals(d, results)] == [place]


def test_an_afternoon_has_no_sunset():
    early, late = (item(a, b, note="Watch the sunset") for a, b in (("14:15", "16:30"), ("16:30", "18:30")))
    dawn, noon = (item(a, b, note="See the sunrise") for a, b in (("05:30", "07:00"), ("11:00", "12:00")))
    wrong_sun(Draft(summary="", days=days(dawn, noon, early, late)))
    assert [i.note for i in (dawn, noon, early, late)] == ["See the sunrise", "", "", "Watch the sunset"]
