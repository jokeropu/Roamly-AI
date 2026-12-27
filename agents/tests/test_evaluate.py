import copy
import datetime as dt

import pytest
from langchain_core.exceptions import ModelRateLimitError

from roamly_agents.brain import SampleBrain
from roamly_agents.evaluate import CASES, DAYS_AHEAD, Case, evaluate, judgement, score

from .conftest import TODAY, FakeTools

START = TODAY + dt.timedelta(days=DAYS_AHEAD)
SIMPLE = [c for c in CASES if not c.model]


def test_there_are_thirty_requests():
    assert len(CASES) == len({c.name for c in CASES}) == 30


async def test_sample_rules_pass_every_simple_request(capsys):
    passed, ran = await evaluate(SampleBrain(), FakeTools(), SIMPLE, 20, 30, TODAY)
    assert (passed, ran) == (len(SIMPLE), len(SIMPLE)), capsys.readouterr().out


async def test_a_usage_limit_stops_the_run(capsys):
    class Limited(SampleBrain):
        async def understand(self, *a):
            raise ModelRateLimitError("limit")

    assert await evaluate(Limited(), FakeTools(), SIMPLE, 20, 30, TODAY) == (0, 0)
    assert "were not run" in capsys.readouterr().out


async def test_a_short_limit_is_waited_for(capsys):
    waited = []

    class Limited(SampleBrain):
        async def choose(self, *a):
            if len(waited) < 2:
                raise ModelRateLimitError("Please retry in 30s.")
            return await super().choose(*a)

    async def sleep(seconds):
        waited.append(seconds)

    assert await evaluate(Limited(), FakeTools(), SIMPLE[:1], 20, 30, TODAY, sleep) == (1, 1)
    assert waited == [31, 31]


@pytest.fixture
async def plan(harness):
    events = await harness().run(f"3 days in Tokyo from Dhaka starting {START}")
    return events[-1]


CASE = Case("c", "", trip={"destination_city": "tokyo", "days": 3})


@pytest.mark.parametrize(
    ("spoil", "says"),
    [
        (lambda p: p["request"].update(days=4), "days is 4"),
        (lambda p: p["request"].update(destination_city="Kyoto"), "destination_city"),
        (lambda p: p["days"].pop(), "do not match"),
        (lambda p: p.update(hotel=None), "hotel is missing"),
        (lambda p: p["review"].update(done=False), "reviewer"),
        (lambda p: p["days"][0].update(items=[]), "is empty"),
    ],
)
async def test_a_bad_plan_is_caught(plan, spoil, says):
    assert score(CASE, plan, START, full=False) == []
    bad = copy.deepcopy(plan)
    spoil(bad["data"]["plan"])
    assert says in " ".join(score(CASE, bad, START, full=False))


def test_a_wrong_outcome_is_caught():
    refused = {"type": "run.refused", "data": {"message": "no"}}
    waiting = {"type": "run.waiting", "data": {"question": {"text": "?", "missing": ["days"]}}}
    assert "expected plan, got refused" in score(CASE, refused, START, full=False)[0]
    assert score(Case("c", "", "ask", ("origin",)), waiting, START, full=False)


def test_outdoor_sights_in_the_rain_are_caught():
    def day(date, rain, category):
        item = {"place": {"name": f"{category} {date}", "category": category}}
        return {"date": date, "weather": {"rain_chance": rain}, "items": [item]}

    assert "outdoors in the rain" in judgement({"days": [day("a", 90, "sights"), day("b", 0, "museums")]})[0]
    assert not judgement({"days": [day("a", 0, "sights"), day("b", 90, "museums")]})
    claimed = day("a", 90, "sights")
    claimed["items"][0]["note"] = "Indoor historical sight."
    assert "is called indoors" in judgement({"days": [claimed]})[0]
    assert not judgement({"days": [day("a", 90, "sights"), day("b", 0, "sights")]})
