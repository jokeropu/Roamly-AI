import pytest
from langchain_core.language_models.fake_chat_models import GenericFakeChatModel
from langchain_core.messages import AIMessage

from roamly_agents.brain import Meter, ModelBrain, SampleBrain
from roamly_agents.models import Draft, TripRequest

from .conftest import FULL, TODAY, FakeTools


async def test_complete_request_makes_a_plan(harness):
    h = harness()
    events = await h.run()
    plan = events[-1]["data"]["plan"]
    assert events[-1]["type"] == "plan.ready"
    assert [d["date"] for d in plan["days"]] == ["2027-03-05", "2027-03-06", "2027-03-07"]
    assert plan["flight"]["id"] == "fl_b" and plan["sample"] is True
    assert plan["days"][0]["weather"]["max_c"] == 12
    started = {e["data"]["agent"] for e in events if e["type"] == "agent.started"}
    assert started == {
        "intake", "supervisor", "flights", "stays", "weather", "activities", "itinerary", "costs", "reviewer",
    }  # fmt: skip


async def test_dates_and_travellers_come_from_the_request_not_the_agent(harness):
    h = harness()
    await h.run()
    args = dict(h.tools.calls)["search_flights"]
    assert args == {
        "origin": "DHA", "destination": "TOK", "depart_date": "2027-03-05", "return_date": "2027-03-07",
        "adults": 1, "currency": "INR",
    }  # fmt: skip


async def test_missing_details_pause_and_resume(harness):
    h = harness()
    text = "5 days Dubai trip from Dhaka with flights"
    first = await h.run(text)
    q = first[-1]["data"]["question"]
    assert first[-1]["type"] == "run.waiting" and q["missing"] == ["start_date"]
    done = await h.run(text, ("q1", "2027-04-01"))
    assert done[-1]["type"] == "plan.ready"
    assert done[-1]["data"]["plan"]["request"]["destination_city"] == "Dubai"


async def test_repeating_a_finished_or_waiting_job_does_no_new_work(harness):
    h = harness()
    text = "5 days Dubai trip from Dhaka"
    assert (await h.run(text)) and [e["type"] for e in await h.run(text)] == ["run.waiting"]
    await h.run(text, ("q1", "2027-04-01"))
    n = len(h.tools.calls)
    again = await h.run(text, ("q1", "2027-04-01"))
    assert [e["type"] for e in again] == ["plan.ready"] and len(h.tools.calls) == n


async def test_answer_to_an_old_question_is_not_used_for_a_new_one(harness):
    h = harness()
    text = "trip to Dubai from Dhaka"
    await h.run(text)
    second = await h.run(text, ("q1", "2027-04-01"))
    assert second[-1]["data"]["question"] == {
        "id": "q2", "text": second[-1]["data"]["question"]["text"], "missing": ["days"],
    }  # fmt: skip
    repeat = await h.run(text, ("q1", "2027-04-01"))
    assert repeat[-1]["data"]["question"]["id"] == "q2"


async def test_gives_up_after_three_unhelpful_answers(harness):
    h = harness()
    await h.run("trip to Dubai")
    for n in (1, 2, 3):
        events = await h.run("trip to Dubai", (f"q{n}", "not sure"))
    assert events[-1]["type"] == "run.error"


async def test_unrelated_request_is_refused_without_searching(harness):
    h = harness()
    events = await h.run("write my essay")
    assert events[-1]["type"] == "run.refused" and h.tools.calls == []


async def test_failed_service_is_reported_and_plan_still_made(harness):
    h = harness(tools=FakeTools(down=("search_flights",)))
    plan = (await h.run())[-1]["data"]["plan"]
    assert plan["flight"] is None and len(plan["days"]) == 3
    assert plan["notices"] == ["Flights: unavailable, because it is closed."]


async def test_missing_places_are_reported_even_when_web_advice_was_found(harness):
    h = harness(tools=FakeTools(down=("search_places",)))
    plan = (await h.run())[-1]["data"]["plan"]
    assert plan["tips"] and plan["notices"] == ["Places: unavailable, because it is closed."]


async def test_missing_restaurants_are_reported_when_sights_were_found(harness):
    class NoFood(FakeTools):
        async def call(self, tool, args):
            res = await super().call(tool, args)
            if args.get("category") == "food":
                return res | {"status": "unavailable", "reason": "Geoapify did not accept the key", "items": []}
            return res

    plan = (await harness(tools=NoFood()).run())[-1]["data"]["plan"]
    assert plan["notices"] == ["Places: no restaurants, because Geoapify did not accept the key."]


async def test_crash_continues_from_the_last_saved_step(harness):
    class Crashes(SampleBrain):
        broken = True

        async def write(self, *a, **k):
            if self.broken:
                raise ConnectionError("model down")
            return await super().write(*a, **k)

    brain = Crashes()
    h = harness(brain=brain)
    with pytest.raises(ConnectionError):
        await h.run()
    n = len(h.tools.calls)
    brain.broken = False
    events = await h.run()
    assert events[-1]["type"] == "plan.ready" and [t for t, _ in h.tools.calls[n:]] == ["get_exchange_rate"]


async def test_invented_options_are_removed(harness):
    class Invents(SampleBrain):
        async def write(self, *a, **k):
            d: Draft = await super().write(*a, **k)
            d.flight_id = "fl_fake"
            d.days[0].items[0].option_id = "pl_fake"
            return d

    plan = (await harness(brain=Invents()).run())[-1]["data"]["plan"]
    assert plan["flight"]["id"] == "fl_b"
    first = plan["days"][0]["items"][0]
    assert first["checked"] is False and first["place"] is None


async def test_model_brain_runs_tools_and_stops():
    call = {"name": "search_flights", "args": {"origin_airport": "DAC", "destination_airport": "HND"}, "id": "1"}

    class Fake(GenericFakeChatModel):
        def bind_tools(self, tools, **k):
            return self

    replies = iter([AIMessage("", tool_calls=[call]), AIMessage("done")])
    seen = []

    async def search(tool, args):
        seen.append((tool, args))
        return {"tool": tool, "status": "ok", "items": []}

    m = Meter(0, 5)
    trip = TripRequest(on_topic=True, destination_city="Tokyo", origin_city="Dhaka", start_date="2027-03-05", days=3)
    await ModelBrain(Fake(messages=replies)).find_flights(trip, search, m)
    assert seen == [("search_flights", {"origin": "DAC", "destination": "HND"})] and m.calls == 2


async def test_model_call_limit(harness):
    class Greedy(SampleBrain):
        async def choose(self, trip, m):
            for _ in range(5):
                m.start()

    events = await harness(brain=Greedy(), max_calls=3).run()
    assert events[-1]["type"] == "run.error"


@pytest.mark.parametrize(
    ("text", "destination", "origin", "days"),
    [
        ("7 days Japan trip from Bangladesh including flights", "Japan", "Bangladesh", 7),
        ("5 days Dubai trip from Dhaka with flights", "Dubai", "Dhaka", 5),
        ("3-day trip to Tokyo with a budget of $1200", "Tokyo", "", 3),
        (FULL, "Tokyo", "Dhaka", 3),
    ],
)
async def test_sample_rules_read_the_examples(text, destination, origin, days):
    t = await SampleBrain().understand(text, [], TODAY, Meter(0, 5))
    assert (t.destination_city, t.origin_city, t.days) == (destination, origin, days)


def agents(events, kind="agent.started"):
    return [e["data"]["agent"] for e in events if e["type"] == kind]


async def test_costs_and_hotel_dates(harness):
    h = harness()
    plan = (await h.run())[-1]["data"]["plan"]
    assert plan["hotel"]["id"] == "ht_a" and plan["costs"]["total"] == 710 * 120
    assert plan["costs"]["budget"] == 1200 * 120 and plan["costs"]["left"] == 490 * 120
    args = dict(h.tools.calls)["search_hotels"]
    assert (args["check_in"], args["check_out"], args["travellers"]) == ("2027-03-05", "2027-03-07", 1)
    assert plan["review"] == {"done": True, "problems": []}


async def test_one_day_trip_needs_no_hotel(harness):
    h = harness()
    plan = (await h.run("1 day in Tokyo from Dhaka starting 2027-03-05"))[-1]["data"]["plan"]
    assert "search_hotels" not in dict(h.tools.calls) and plan["hotel"] is None and plan["costs"]["missing"] == []


async def test_expensive_choice_is_sent_back_when_over_budget(harness):
    class Lavish(SampleBrain):
        async def write(self, trip, results, previous, faults, m):
            d = await super().write(trip, results, previous, faults, m)
            if not faults:
                d.hotel_id = "ht_b"
            else:
                assert "ht_a" in faults[0]
            return d

    events = await harness(brain=Lavish()).run()
    assert agents(events).count("itinerary") == 2 and events[-1]["data"]["plan"]["hotel"]["id"] == "ht_a"


class Picky(SampleBrain):
    def __init__(self, times):
        self.times = times

    async def review(self, *a):
        self.times -= 1
        return ["Too much walking on day 1"] if self.times >= 0 else []


async def test_reviewer_sends_the_plan_back_and_then_accepts(harness):
    events = await harness(brain=Picky(1)).run()
    assert agents(events).count("reviewer") == 2
    assert events[-1]["data"]["plan"]["review"] == {"done": True, "problems": []}


async def test_reviewer_stops_after_two_rewrites_and_shows_what_is_left(harness):
    events = await harness(brain=Picky(99)).run()
    assert agents(events).count("itinerary") == 3
    assert events[-1]["data"]["plan"]["review"]["problems"] == ["Too much walking on day 1"]


async def test_failed_reviewer_does_not_lose_the_plan(harness):
    class NoReview(SampleBrain):
        async def review(self, *a):
            raise ConnectionError

    events = await harness(brain=NoReview()).run()
    assert events[-1]["data"]["plan"]["review"] == {"done": False, "problems": []}


async def test_backup_model_answers_and_the_failed_one_rests():
    asked = []
    now = [100.0]

    class Broken(GenericFakeChatModel):
        def bind_tools(self, tools, **k):
            asked.append("main")
            raise ConnectionError

    class Backup(GenericFakeChatModel):
        def bind_tools(self, tools, **k):
            asked.append("backup")
            return self

    brain = ModelBrain(
        Broken(messages=iter([])), Backup(messages=iter([AIMessage("done")] * 3)), clock=lambda: now[0]
    )  # fmt: skip
    trip = TripRequest(on_topic=True, destination_city="Tokyo", origin_city="Dhaka", start_date="2027-03-05", days=3)

    async def search(tool, args):
        return {}

    m = Meter(0, 20)
    await brain.find_flights(trip, search, m)
    await brain.find_flights(trip, search, m)
    assert asked == ["main", "backup", "backup"] and m.calls == 3
    now[0] += 301
    await brain.find_flights(trip, search, m)
    assert asked[3:] == ["main", "backup"]


async def test_the_supervisor_says_why_unless_its_words_are_unsafe(harness):
    class Says(SampleBrain):
        reason = "You asked for a full trip."

        async def choose(self, trip, m):
            return (await super().choose(trip, m)).model_copy(update={"reason": self.reason})

    events = await harness(brain=Says()).run()
    told = next(e["data"] for e in events if e["type"] == "agent.finished" and e["data"]["agent"] == "supervisor")
    assert told["reason"] == "You asked for a full trip."
    assert events[-1]["data"]["plan"]["team"]["reason"] == told["reason"]
    brain = Says()
    brain.reason = "Book at www.example.com"
    assert (await harness(brain=brain).run())[-1]["data"]["plan"]["team"]["reason"] == ""


@pytest.mark.parametrize("harmful", [False, True])
async def test_a_request_without_a_place_is_asked_about_not_refused(harness, harmful):
    class Strict(SampleBrain):
        async def understand(self, *args):
            trip = await super().understand(*args)
            return trip.model_copy(update={"on_topic": bool(trip.destination_city), "harmful": harmful})

    h = harness(brain=Strict())
    last = (await h.run("I want a 4 day trip from Dhaka starting 2027-03-05"))[-1]
    assert last["type"] == ("run.refused" if harmful else "run.waiting")
    assert harmful or last["data"]["question"]["missing"] == ["destination"]
