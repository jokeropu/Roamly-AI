from roamly_agents.graph import apply_preferences
from roamly_agents.models import TripRequest
from roamly_agents.runner import Execute, Preferences, execute

from .conftest import FIRST

SAVED = {"home_city": "Dhaka", "needs": ["Diet: halal", "Pace: slow"]}


async def test_saved_home_and_needs_are_used(harness):
    h = harness()
    request = Execute(request_text="3 days in Tokyo starting 2027-03-05", preferences=Preferences(**SAVED))
    events = [e async for e in execute(h.graph, FIRST, request, 30)]
    plan = events[-1]["data"]["plan"]
    assert plan["request"]["origin_city"] == "Dhaka" and "search_flights" in dict(h.tools.calls)
    assert len(plan["days"][0]["items"]) == 3  # one sight, lunch and dinner
    assert plan["notices"] == [
        "You leave from Dhaka, your saved home city.",
        "Your saved preferences were used. Diet: halal. Pace: slow.",
    ]


def test_the_request_wins_over_saved_preferences():
    trip = TripRequest(on_topic=True, origin_city="Delhi")
    apply_preferences(trip, SAVED)
    assert trip.origin_city == "Delhi" and "this request wins" in trip.needs[0]
    no_flights = TripRequest(on_topic=True, wants_flights=False)
    apply_preferences(no_flights, SAVED | {"needs": []})
    assert no_flights.origin_city == "" and no_flights.assumptions == []
