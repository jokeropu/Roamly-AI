import pytest

from roamly_agents.brain import SampleBrain
from roamly_agents.models import Revision, TripRequest

from .conftest import FIRST, FULL, SECOND, THIRD, FakeTools


async def planned(harness, **kw):
    h = harness(**kw)
    await h.run()
    h.tools.calls.clear()
    return h


def tools(h):
    """What was searched. A rate is looked up for every plan, and the tool server keeps it for half a day."""
    return {name for name, _ in h.tools.calls} - {"get_exchange_rate"}


async def change(h, text, base=FIRST, run_id=SECOND, **kw):
    return await h.run(run_id=run_id, change=(base, text), **kw)


async def test_change_that_needs_no_search_reuses_results(harness):
    h = await planned(harness)
    events = await change(h, "A slower pace please")
    plan = events[-1]["data"]["plan"]
    assert tools(h) == set()
    # A sight and lunch, with dinner on all but the last day.
    assert [len(d["items"]) for d in plan["days"]] == [3, 3, 2]
    assert plan["change"] == "A slower pace please" and plan["differences"] == ["Daily plan: 11 to 8 items"]
    assert events[-1]["data"]["usage"] == {"model_calls": 0, "input_tokens": 0, "output_tokens": 0}


async def test_new_length_searches_again_and_replaces_old_prices(harness):
    h = await planned(harness)
    plan = (await change(h, "Make it 4 days"))[-1]["data"]["plan"]
    assert {"search_flights", "search_hotels", "get_weather", "search_places"} <= tools(h)
    assert dict(h.tools.calls)["search_hotels"]["check_out"] == "2027-03-08"
    assert len(plan["days"]) == 4 and "Days: 3 to 4" in plan["differences"]
    assert len(plan["other_flights"]) == 1


async def test_only_the_agents_asked_for_search_again(harness):
    h = await planned(harness)
    await change(h, "Check the prices again")
    assert tools(h) == {"search_flights", "search_hotels"}


async def test_flights_can_be_dropped_and_old_notice_goes(harness):
    h = await planned(harness, tools=FakeTools(down=("search_flights",)))
    plan = (await change(h, "I have no flights to book"))[-1]["data"]["plan"]
    assert plan["flight"] is None and plan["notices"] == [] and plan["costs"]["missing"] == []


async def test_new_city_starts_a_fresh_draft(harness):
    class Moves(SampleBrain):
        previous = "unset"

        async def revise(self, trip, *a):
            return Revision(on_topic=True, trip=trip.model_copy(update={"destination_city": "Osaka"}))

        async def write(self, trip, results, previous, faults, m):
            self.previous = previous
            return await super().write(trip, results, previous, faults, m)

    brain = Moves()
    h = await planned(harness, brain=brain)
    plan = (await change(h, "Go to Osaka"))[-1]["data"]["plan"]
    assert brain.previous is None and "Destination: Tokyo to Osaka" in plan["differences"]
    assert {"search_flights", "search_hotels", "get_weather", "search_places", "search_web"} == tools(h)


async def test_changes_build_on_each_other_and_the_first_plan_stays(harness):
    h = await planned(harness)
    await change(h, "A slower pace")
    plan = (await change(h, "A better hotel", SECOND, THIRD))[-1]["data"]["plan"]
    assert plan["request"]["changes"] == ["A slower pace", "A better hotel"]
    assert plan["hotel"]["id"] == "ht_b" and len(plan["days"][0]["items"]) == 3
    first = (await h.run())[-1]["data"]["plan"]
    assert first["hotel"]["id"] == "ht_a" and len(first["days"][0]["items"]) == 4 and "change" not in first


async def test_a_change_can_start_from_an_older_plan(harness):
    h = await planned(harness)
    await change(h, "A slower pace")
    plan = (await change(h, "A better hotel", FIRST, THIRD))[-1]["data"]["plan"]
    assert len(plan["days"][0]["items"]) == 4 and plan["request"]["changes"] == ["A better hotel"]


async def test_change_with_a_past_date_asks_and_continues(harness):
    h = await planned(harness)
    events = await change(h, "Start on 2020-01-01")
    assert events[-1]["type"] == "run.waiting" and events[-1]["data"]["question"]["missing"] == ["start_date"]
    done = await change(h, "Start on 2020-01-01", answer=("q1", "2027-05-01"))
    plan = done[-1]["data"]["plan"]
    assert plan["days"][0]["date"] == "2027-05-01"
    assert plan["request"]["changes"] == ["Start on 2020-01-01 2027-05-01"]


async def test_unrelated_change_is_refused(harness):
    h = await planned(harness)
    events = await change(h, "Write my homework")
    assert events[-1]["type"] == "run.refused" and "the plan is as it was" in events[-1]["data"]["message"]
    assert h.tools.calls == []


async def test_change_to_a_plan_that_is_gone(harness):
    events = await change(harness(), "A slower pace")
    assert events[-1]["type"] == "run.error" and "no longer" in events[-1]["data"]["message"]


async def test_a_change_gets_two_rewrites_like_a_first_plan(harness):
    class Picky(SampleBrain):
        async def review(self, *a):
            return ["Still wrong"]

    h = await planned(harness, brain=Picky())
    events = await change(h, "A slower pace")
    assert [e["data"].get("agent") for e in events if e["type"] == "agent.started"].count("itinerary") == 3


async def test_plan_saved_before_hotels_existed_can_be_changed(harness):
    h = await planned(harness)
    config = {"configurable": {"thread_id": FIRST}}
    v = (await h.graph.aget_state(config)).values
    old_plan = {k: x for k, x in v["plan"].items() if k not in ("hotel", "costs", "review", "other_hotels")}
    old_draft = {k: x for k, x in v["draft"].items() if k != "hotel_id"}
    await h.graph.aupdate_state(config, {"plan": old_plan, "draft": old_draft}, as_node="finish")
    real = h.graph.aget_state

    async def without_hotels(c):
        s = await real(c)
        if c == config:
            s.values["results"] = [r for r in s.values["results"] if r["tool"] != "search_hotels"]
        return s

    h.graph.aget_state = without_hotels
    plan = (await change(h, "A slower pace"))[-1]["data"]["plan"]
    assert tools(h) == {"search_hotels"} and plan["hotel"]["id"] == "ht_a"
    assert "Hotel: none to Plain" in plan["differences"]


async def test_failed_run_reports_what_it_used(harness):
    class Fails(SampleBrain):
        async def choose(self, trip, m):
            m.start()
            return await super().choose(trip, m)

        async def write(self, *a):
            raise ConnectionError

    h = harness(brain=Fails())
    seen = []
    with pytest.raises(ConnectionError):
        from roamly_agents.runner import Execute, execute

        async for e in execute(h.graph, FIRST, Execute(request_text=FULL), 30):
            seen.append(e)
    assert seen[-1]["type"] == "run.usage" and seen[-1]["data"]["model_calls"] == 1


def test_models_are_not_offered_the_changes_field():
    assert "changes" not in str(TripRequest.model_json_schema()) and "changes" not in str(Revision.model_json_schema())


@pytest.mark.parametrize(
    ("city", "lat", "expected"), [("Osaka", 35.7, None), ("Osaka", 34.7, 34.7), ("Tokyo", 0, 35.7)]
)
async def test_rough_position_follows_the_city(harness, city, lat, expected):
    class Placed(SampleBrain):
        async def understand(self, *a):
            return (await super().understand(*a)).model_copy(update={"destination_lat": 35.7, "destination_lon": 139.7})

        async def revise(self, trip, *a):
            lon = trip.destination_lon if lat == 35.7 else 135.5
            update = {"destination_city": city, "destination_lat": lat, "destination_lon": lon, "days": 4}
            return Revision(on_topic=True, trip=trip.model_copy(update=update))

    h = await planned(harness, brain=Placed())
    await change(h, "a change")
    assert dict(h.tools.calls)["get_weather"].get("near_lat") == expected
