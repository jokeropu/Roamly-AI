"""Plain-code checks and assembly. Nothing here calls a model."""

import datetime as dt
import itertools
import math
import re
from collections.abc import Iterator
from typing import Any

from .budget import Rates, cheaper_choices, hotel_cost, work_out
from .guard import remove_unsafe, unsafe_parts
from .models import MARKET, Day, Draft, Item, TripRequest
from .options import options_by_id

# A trip across a city by car or public transport, in km/h, and a distance in km that is easy to walk.
CITY_SPEED, WALK = 25, 1.5
# Sights this close together, in km, are often on the same grounds and share a ticket.
SAME_GROUNDS = 0.2
RAIN_LIKELY = 60
ROOM_READY = "14:00"

_TIME = re.compile(r"([01]\d|2[0-3]):[0-5]\d")

QUESTIONS = {
    "destination": "which city would you like to visit",
    "start_date": "what date does the trip start",
    "days": "how many days will it last (1 to 14)",
    "origin": "which city will you leave from, or do you not need flights",
}


def question_text(missing: list[str]) -> str:
    parts = [QUESTIONS[m] for m in missing]
    joined = parts[0] if len(parts) == 1 else ", ".join(parts[:-1]) + ", and " + parts[-1]
    return "To plan this trip I need to know: " + joined + "?"


def problems(draft: Draft, trip: TripRequest, results: list[dict[str, Any]]) -> list[str]:
    """Everything wrong with a draft, in words the itinerary writer can act on."""
    out = []
    flights, places = options_by_id(results, "search_flights"), options_by_id(results, "search_places")
    pages = options_by_id(results, "search_web")
    hotels = options_by_id(results, "search_hotels")
    want = trip.dates()
    if [d.date for d in draft.days] != want:
        out.append(f"days must be exactly these dates in order: {', '.join(want)}")
    if flights and draft.flight_id not in flights:
        out.append("flight_id must be the ID of one of the flight options")
    if not flights and draft.flight_id:
        out.append("flight_id must be empty because there are no flight options")
    if hotels and draft.hotel_id not in hotels:
        out.append("hotel_id must be the ID of one of the hotel options")
    if not hotels and draft.hotel_id:
        out.append("hotel_id must be empty because there are no hotel options")
    for day in draft.days:
        if not day.items:
            out.append(f"{day.date} has no items")
        previous_end = "00:00"
        for it in day.items:
            if not _TIME.fullmatch(it.start) or not _TIME.fullmatch(it.end):
                out.append(f"{day.date}: '{it.title}' needs times written as HH:MM")
                continue
            if it.kind != "flight" and it.end <= it.start:
                out.append(f"{day.date}: '{it.title}' ends before it starts")
            if it.start < previous_end:
                out.append(f"{day.date}: '{it.title}' overlaps the item before it")
            # An overnight flight can land the next day, so it blocks the rest of this one.
            previous_end = it.end if it.end > it.start else "23:59"
            if it.option_id and it.option_id not in places | flights | hotels:
                out.append(f"{day.date}: option_id {it.option_id} does not exist")
            if it.kind == "meal" and clashes(places.get(it.option_id, {"name": ""}), trip.diet):
                out.append(f"{day.date}: '{it.title}' does not suit a {trip.diet} traveller, so use another restaurant")
    out += unsafe_parts(draft, trip)
    out += [f"source_id {t.source_id} does not exist" for t in draft.tips if t.source_id and t.source_id not in pages]
    return out


def repeated(draft: Draft, results: list[dict[str, Any]]) -> list[str]:
    """Sights that the plan visits more than once. Eating somewhere twice is fine."""
    places = options_by_id(results, "search_places")
    visits = [i.option_id for d in draft.days for i in d.items if places.get(i.option_id, {}).get("category") != "food"]
    names = sorted({places[k]["name"] for k in visits if k in places and visits.count(k) > 1})
    if not names:
        return []
    return [f"visit these only once, and use other places or free time instead: {', '.join(names)}"]


def free_repeats(draft: Draft, trip: TripRequest, results: list[dict[str, Any]]) -> None:
    """Free time instead of a second visit, when the writer could not avoid one."""
    places, seen, said = options_by_id(results, "search_places"), set(), ". ".join(trip.changes).casefold()
    for day in draft.days:
        for it in day.items:
            place = places.get(it.option_id)
            if not place or place["category"] == "food" or place["name"].casefold() in said:
                continue
            if it.option_id in seen:
                it.title, it.kind, it.option_id, it.note = "Free time", "rest", "", ""
            seen.add(it.option_id or place["id"])


def rain_and_museums(draft: Draft, results: list[dict[str, Any]]) -> tuple[list[str], list[str]]:
    """Days when rain is likely that have outdoor sights and no museum, then dry days that have a museum."""
    places = options_by_id(results, "search_places")
    rain = {
        w["date"]: w.get("rain_chance") or 0 for r in results if r["tool"] == "get_weather" for w in r.get("items", [])
    }
    kinds = {d.date: {places[i.option_id]["category"] for i in d.items if i.option_id in places} for d in draft.days}
    wet = [
        date
        for date, found in kinds.items()
        if rain.get(date, 0) >= RAIN_LIKELY and "museums" not in found and found & {"sights", "nature"}
    ]
    return wet, [date for date, found in kinds.items() if rain.get(date, 0) < RAIN_LIKELY and "museums" in found]


def wrong_sun(draft: Draft) -> None:
    """Take out notes about a sunset in the afternoon or a sunrise after breakfast."""
    for it in (i for d in draft.days for i in d.items):
        if (it.end < "17:00" and "sunset" in it.note.casefold()) or (
            it.start >= "09:00" and "sunrise" in it.note.casefold()
        ):
            it.note = ""


def wet_days(draft: Draft, results: list[dict[str, Any]]) -> list[str]:
    """Outdoor sights on a day when rain is likely, while a dry day has a museum that could change places with them."""
    return [
        f"rain is likely on {a}, but its sights are outdoors. Swap them with the museum on {b}, if it is open then"
        for a, b in zip(*rain_and_museums(draft, results), strict=False)
    ]


_WEATHER = re.compile(r"\b(rain\w*|wet|dry|sun|sunny|weather|umbrella|forecast|indoors?|outdoors?)\b", re.I)
_DAY_WISH = re.compile(r"day\b", re.I)


def swapped(draft: Draft, results: list[dict[str, Any]], wet: str, dry: str) -> Iterator[Draft]:
    """Ways to bring the museum of a dry day to a wet one: the two whole days first, then one sight for one museum."""
    places = options_by_id(results, "search_places")

    def pair() -> tuple[Draft, Day, Day]:
        d = draft.model_copy(deep=True)
        by_date = {day.date: day for day in d.days}
        return d, by_date[wet], by_date[dry]

    d, a, b = pair()
    # The first and last day are built around the journey and the room.
    ends = {draft.days[0].date, draft.days[-1].date}
    if not {wet, dry} & ends and all(i.kind != "flight" for i in a.items + b.items):
        a.items, b.items, a.title, b.title = b.items, a.items, b.title, a.title
        for it in a.items + b.items:
            it.note = "" if _WEATHER.search(it.note) else it.note
        yield d

    def category(it: Item) -> str:
        return str(places.get(it.option_id, {}).get("category", ""))

    for n, m in itertools.product(range(len(a.items)), range(len(b.items))):
        d, a, b = pair()
        sight, museum = a.items[n], b.items[m]
        if category(sight) not in ("sights", "nature") or category(museum) != "museums":
            continue
        for day, old, new in ((a, sight, museum), (b, museum, sight)):
            name = places[old.option_id]["name"]
            day.title = day.title.replace(name, places[new.option_id]["name"])
        for part in ("title", "kind", "option_id", "note"):
            one, other = getattr(sight, part), getattr(museum, part)
            setattr(sight, part, other)
            setattr(museum, part, one)
        for it in (sight, museum):
            it.note = "" if _WEATHER.search(it.note) else it.note
        yield d


def keep_dry(draft: Draft, trip: TripRequest, results: list[dict[str, Any]]) -> bool:
    """Move museums to rainy days in code, when that makes nothing else worse. True when something moved."""
    # Someone who names a day, or who has asked for a change, may have chosen what happens when.
    if trip.changes or _DAY_WISH.search(". ".join([*trip.needs, *trip.interests])) or problems(draft, trip, results):
        return False

    def flaws(d: Draft) -> int:
        advice = [*too_far(d, results), *split_sights(d, results), *no_lunch(d, trip, results)]
        return len(advice) + len(shut(d, results)) + len(early_check_in(d))

    def better() -> Draft | None:
        wet, dry = rain_and_museums(draft, results)
        for a, b in itertools.product(wet, dry):
            for d in swapped(draft, results, a, b):
                fewer = len(rain_and_museums(d, results)[0]) < len(wet)
                if fewer and flaws(d) <= flaws(draft) and not problems(d, trip, results):
                    return d
        return None

    moved = False
    while found := better():  # each round leaves one rainy day fewer
        draft.days, moved = found.days, True
    return moved


def kilometres(a: dict[str, Any], b: dict[str, Any]) -> float:
    lat = math.radians((a["lat"] + b["lat"]) / 2)
    return math.hypot(a["lat"] - b["lat"], (a["lon"] - b["lon"]) * math.cos(lat)) * 111.2


def minutes(time: str) -> int:
    return int(time[:2]) * 60 + int(time[3:])


def too_far(draft: Draft, results: list[dict[str, Any]]) -> list[str]:
    """Stops that leave too little time to get from one to the next."""
    places = {k: p for k, p in options_by_id(results, "search_places").items() if p.get("lat") and p.get("lon")}
    out = []
    for day in draft.days:
        before, free = None, 0
        for it in day.items:
            if it.option_id not in places:
                if it.kind != "transport":
                    free -= minutes(it.end) - minutes(it.start)
                continue
            if before:
                a, b = places[before.option_id], places[it.option_id]
                far = kilometres(a, b)
                need = math.ceil(far / CITY_SPEED * 12) * 5
                if far > WALK and minutes(it.start) - minutes(before.end) + free < need:
                    out.append(
                        f"{day.date}: '{before.title}' and '{it.title}' are about {far:.0f} km apart. Leave at least "
                        f"{need} minutes between them, or use something closer, such as 'Lunch nearby' without a place"
                    )
            before, free = it, 0
    return out


def split_sights(draft: Draft, results: list[dict[str, Any]]) -> list[str]:
    """Neighbouring sights with something else in between, such as two parts of one palace with lunch between them."""
    places = options_by_id(results, "search_places")
    out = []
    for day in draft.days:
        stops = [i for i in day.items if i.kind not in ("transport", "rest")]
        sights = [
            (n, p)
            for n, i in enumerate(stops)
            if (p := places.get(i.option_id)) and p["category"] != "food" and p.get("lat") and p.get("lon")
        ]
        for k, (n, a) in enumerate(sights):
            for m, b in sights[k + 1 :]:
                between = {p["id"] for x, p in sights if n < x < m and kilometres(a, p) <= SAME_GROUNDS}
                if a["id"] != b["id"] and m - n - 1 > len(between) and kilometres(a, b) <= SAME_GROUNDS:
                    out.append(
                        f"{day.date}: '{a['name']}' and '{b['name']}' are next to each other and may share a ticket. "
                        "Visit one right after the other, with nothing in between"
                    )
    return out


_CHECK_IN = re.compile(r"^(?!.*\b(?:airport|flight)\b).*\bcheck(?:ing)?[ -]?in\b", re.I)


def early_check_in(draft: Draft) -> list[Item]:
    """Check-ins on the first day before rooms are usually ready."""
    return [
        i
        for d in draft.days[:1]
        for i in d.items
        if i.kind not in ("flight", "transport") and i.start < ROOM_READY and _CHECK_IN.search(i.title)
    ]


_ANY_MEAL = re.compile(
    r"(?:(?:vegetarian|vegan|halal|kosher|local|light|late|early) )?(lunch|dinner)(?: nearby| near (?!.*\bhotel\b).+)?",
    re.I,
)


_MEAT = re.compile(
    r"\b(sea ?food|steak\w*|bbq|barbe[cq]ue|kebabs?|fish\w*|crabs?|lobsters?|oysters?|prawns?|sushi|chicken|duck|beef"
    r"|mutton|pork|meat\w*|ribs?)\b",
    re.I,
)
_PORK = re.compile(r"\b(pork|ham|bacon|bak kut teh)\b", re.I)


def clashes(place: dict[str, Any], diet: str) -> bool:
    """A restaurant whose own name speaks against the diet, unless its source says that it caters for it."""
    if not diet or place.get("category", "food") != "food" or place.get("diet") == diet:
        return False
    return bool((_MEAT if diet in ("vegan", "vegetarian") else _PORK).search(place["name"]))


_MARKET = re.compile(MARKET, re.I)
_OPEN_DAYS = re.compile(r"\b(weekend|(?:mon|tues|wednes|thurs|fri|satur|sun)day)\b", re.I)


def open_days(name: str) -> list[str]:
    """The weekdays in the name of a market, such as Chatuchak Weekend Market. Empty when it names none."""
    named = [d.capitalize() for d in _OPEN_DAYS.findall(name)] if _MARKET.search(name) else []
    return [*named, "Saturday", "Sunday"] if "Weekend" in named else named


def left_out(draft: Draft, trip: TripRequest, results: list[dict[str, Any]]) -> list[str]:
    """A kind of place that the traveller likes, that was found, and that the plan never visits."""
    places = [p for p in options_by_id(results, "search_places").values() if p["category"] != "food"]
    visited = {i.option_id for d in draft.days for i in d.items}
    weekdays = {f"{dt.date.fromisoformat(date):%A}" for date in trip.dates()}
    likes, said = ". ".join(trip.interests), ". ".join(trip.changes)
    out = []
    for kind, word, fits in (
        ("market", _MARKET, lambda p: bool(_MARKET.search(p["name"]))),
        ("beach", re.compile("beach", re.I), lambda p: p["category"] == "beaches"),
        ("museum", re.compile("museum", re.I), lambda p: p["category"] == "museums"),
    ):
        # A later change may say that they want no more of these.
        if not word.search(likes) or word.search(said):
            continue
        found = [p for p in places if fits(p)]
        can = [p for p in found if (weekdays - set(p.get("closed_on", []))) & set(open_days(p["name"]) or weekdays)]
        if can and not any(p["id"] in visited for p in found):
            names = ", ".join(f"{p['name']} ({p['id']})" for p in can[:5])
            out.append(
                f"the traveller likes this kind of place, but the plan has no {kind}. Add one that fits: {names}"
            )
    return out


def shut(draft: Draft, results: list[dict[str, Any]]) -> list[tuple[str, Item, str]]:
    """Visits at a time when the place usually lets nobody in, each with the reason."""
    places = options_by_id(results, "search_places")
    out = []
    for day in draft.days:
        weekday = f"{dt.date.fromisoformat(day.date):%A}"
        for it in day.items:
            place = places.get(it.option_id, {})
            only = open_days(place.get("name", ""))
            opens, last = place.get("opens", ""), place.get("last_entry", "")
            if weekday in place.get("closed_on", []) or (only and weekday not in only):
                out.append((day.date, it, f"closed on {weekday}s"))
            elif _TIME.fullmatch(opens) and it.start < opens:
                out.append((day.date, it, f"closed until {opens}"))
            # Some places close after midnight, and then the last entry says nothing about the day.
            elif _TIME.fullmatch(opens) and _TIME.fullmatch(last) and opens < last < it.start:
                out.append((day.date, it, f"closed to new visitors after {last}"))
    return out


_MEALS = re.compile(r"\b(lunch(?:es)?|dinners?|meals?|restaurants?|food)\b", re.I)


def add_dinners(draft: Draft, trip: TripRequest) -> None:
    """Writers often forget dinner. The last evening is left out, because the traveller flies home that day."""
    if _MEALS.search(". ".join(trip.changes)):
        return  # the traveller has a say in the meals, so the writer's version stays
    for day in draft.days[:-1]:
        if not day.items or any(i.start >= "16:00" and i.kind == "meal" for i in day.items):
            continue
        last = day.items[-1]
        start = max(minutes(last.end) + 15, 19 * 60)
        if last.end <= last.start or start > 21 * 60:
            continue
        end = start + 90
        day.items.append(
            Item(
                start=f"{start // 60}:{start % 60:02}",
                end=f"{end // 60}:{end % 60:02}",
                title="Dinner nearby",
                kind="meal",
            )
        )


def no_lunch(draft: Draft, trip: TripRequest, results: list[dict[str, Any]]) -> list[str]:
    """Days with sights that run from the morning into the afternoon without a meal around noon."""
    if _MEALS.search(". ".join(trip.changes)):
        return []
    places = options_by_id(results, "search_places")
    out = []
    for day in draft.days:
        items = [i for i in day.items if i.kind not in ("flight", "transport")]
        if not items or items[0].start > "11:00" or items[-1].end < "15:00":
            continue
        if any(i.option_id in places for i in items) and not any(
            i.kind == "meal" and "10:30" <= i.start <= "15:00" for i in items
        ):
            out.append(f"{day.date} has no lunch. Add one between 11:30 and 14:00, and shorten a long rest around it")
    return out


_SLOW = re.compile(r"\b(slow\w*|relax\w*|rest|restful|sleep\w*|easy|late start)\b", re.I)


def idle_morning(draft: Draft, trip: TripRequest, results: list[dict[str, Any]]) -> list[str]:
    """A first day whose morning is spent waiting for the room, although there is a lot to see."""
    if not draft.days or _SLOW.search(". ".join([*trip.needs, *trip.interests, *trip.changes])):
        return []
    items, places = draft.days[0].items, options_by_id(results, "search_places")
    morning = [i for i in items if i.kind == "rest" and i.end > i.start]
    waiting = sum(max(0, min(minutes(i.end), 14 * 60) - max(minutes(i.start), 9 * 60)) for i in morning)
    sights = any(places.get(i.option_id, {}).get("category", "food") != "food" for i in items if i.start < "14:00")
    if waiting < 120 or sights or not places:
        return []
    return [
        f"{draft.days[0].date}: the traveller waits for hours before the first sight. Visit one or two sights between "
        "09:00 and 14:00, with lunch near them, and check in at the hotel later that day"
    ]


_GO_BACK = re.compile(r"\b(hotel|return|go back|going back|head back|back to|back in)\b", re.I)


def open_meals(draft: Draft, results: list[dict[str, Any]]) -> list[tuple[Item, dict[str, Any]]]:
    """Lunches and dinners without a restaurant, each with the stop before it, else the one after it, else the hotel."""
    places = options_by_id(results, "search_places")
    hotel = options_by_id(results, "search_hotels").get(draft.hotel_id, {})
    out = []
    for day in draft.days:
        stops = [
            (i, p)
            for i, it in enumerate(day.items)
            if (p := places.get(it.option_id)) and p.get("lat") and p.get("lon") and p["category"] != "food"
        ]
        for i, it in enumerate(day.items):
            if it.kind != "meal" or it.option_id in places or not _ANY_MEAL.fullmatch(it.title.strip()):
                continue
            near = [p for n, p in stops if n < i][-1:] + [p for _, p in stops[:1]]
            room = [hotel] if hotel.get("lat") and hotel.get("lon") else []
            since = day.items[max([n for n, _ in stops if n < i], default=-1) + 1 : i]
            went_back = any(x.kind in ("transport", "rest") and _GO_BACK.search(x.title) for x in since)
            # On the day of arrival there may be no stop yet.
            near = room + near if went_back else near + room
            if near:
                out.append((it, near[0]))
    return out


def seat(meal: Item, options: list[dict[str, Any]], used: set[str], diet: str) -> None:
    """Put the first unused restaurant into a meal, one that is known to suit the diet if there is any."""
    fresh = [o for o in options if o["id"] not in used and not clashes(o, diet)]
    fresh.sort(key=lambda o: bool(diet) and o.get("diet") != diet)
    if not fresh:
        if diet:
            meal.note = f"Look for a place with {diet} dishes."
        return
    place = fresh[0]
    kind = "Lunch" if "lunch" in meal.title.lower() else "Dinner"
    used.add(place["id"])
    meal.option_id, meal.title = place["id"], f"{kind} at {place['name']}"
    if not diet:
        meal.note = "Close to your other stops."
    elif place.get("diet") == diet:
        meal.note = f"Listed as serving {diet} food."
    else:
        meal.note = f"Check that it has {diet} dishes before you go."


def repair(draft: Draft, trip: TripRequest, results: list[dict[str, Any]]) -> Draft:
    """Make a draft safe when the writer could not fix it: drop bad references, never invent."""
    flights, places = options_by_id(results, "search_flights"), options_by_id(results, "search_places")
    pages, hotels = options_by_id(results, "search_web"), options_by_id(results, "search_hotels")
    d = draft.model_copy(deep=True)
    if d.flight_id not in flights:
        d.flight_id = min(flights, key=lambda k: flights[k]["price"]) if flights else ""
    if d.hotel_id not in hotels:
        d.hotel_id = min(hotels, key=lambda k: hotel_cost(hotels[k])) if hotels else ""
    found = {day.date: day for day in d.days}
    d.days = [found.get(date) or Day(date=date, title="Free day", items=[]) for date in trip.dates()]
    for day in d.days:
        kept, previous_end = [], "00:00"
        for it in sorted(day.items, key=lambda i: i.start):
            valid = _TIME.fullmatch(it.start) and _TIME.fullmatch(it.end)
            if not valid or it.start < previous_end or (it.kind != "flight" and it.end <= it.start):
                continue
            if it.option_id not in places | flights | hotels:
                it.option_id = ""
            if it.kind == "meal" and clashes(places.get(it.option_id, {"name": ""}), trip.diet):
                it.option_id, it.note = "", ""
                it.title = "Lunch nearby" if it.start < "16:00" else "Dinner nearby"
            previous_end = it.end if it.end > it.start else "23:59"
            kept.append(it)
        day.items = kept
    for tip in d.tips:
        if tip.source_id not in pages:
            tip.source_id = ""
    remove_unsafe(d, trip)
    return d


_MOMENT = re.compile(r"\d{4}-\d\d-\d\d \d\d:\d\d")
_FLIGHT_TIME = re.compile(r"\b(flights?|fly|leave|depart\w*|morning|afternoon|evening|night|overnight|late)\b", re.I)


def lost_hours(draft: Draft, trip: TripRequest, results: list[dict[str, Any]]) -> list[str]:
    """A flight that lands much sooner at no extra cost, unless the traveller has a wish about the flight."""
    flights = options_by_id(results, "search_flights")
    chosen = flights.get(draft.flight_id)
    # A service can leave a time out or write it in another way, and then there is nothing to compare.
    flights = {k: f for k, f in flights.items() if _MOMENT.fullmatch(f.get("arrive_at", ""))}
    if not chosen or chosen["id"] not in flights or _FLIGHT_TIME.search(". ".join([*trip.needs, *trip.changes])):
        return []

    def lands(f: dict[str, Any]) -> dt.datetime:
        return dt.datetime.fromisoformat(f["arrive_at"])

    better = [
        f
        for f in flights.values()
        if f["currency"] == chosen["currency"]
        and f["price"] <= chosen["price"]
        and f["stops"] <= chosen["stops"]
        and lands(chosen) - lands(f) >= dt.timedelta(hours=3)
        and lands(f).hour >= 6  # landing in the middle of the night wins no time
    ]
    if not better:
        return []
    best = min(better, key=lands)
    return [
        f"use flight_id {best['id']}, which lands at {best['arrive_at']} instead of {chosen['arrive_at']} and costs no "
        "more. Plan the first day around it"
    ]


def faults(draft: Draft, trip: TripRequest, results: list[dict[str, Any]], rates: Rates) -> tuple[list[str], list[str]]:
    """Mistakes that must be fixed, then advice that may be impossible to follow."""
    if wrong := problems(draft, trip, results):
        return wrong, []
    no_entry = [
        f"{date}: '{it.title}' at {it.start} is usually {why}. Move it to a time when it is open, or leave it out"
        for date, it, why in shut(draft, results)
    ]
    early = [
        f"{draft.days[0].date}: '{i.title}' is at {i.start}, but rooms are usually ready from about {ROOM_READY}. "
        "Leave the bags at the hotel instead, and check in later"
        for i in early_check_in(draft)
    ]
    stops = [
        *repeated(draft, results),
        *wet_days(draft, results),
        *split_sights(draft, results),
        *too_far(draft, results),
    ]
    return [], [
        *no_entry,
        *left_out(draft, trip, results),
        *no_lunch(draft, trip, results),
        *idle_morning(draft, trip, results),
        *early,
        *stops,
        *(cheaper_choices(draft, trip, results, rates) or lost_hours(draft, trip, results)),
    ]


def differences(old: dict[str, Any], new: dict[str, Any]) -> list[str]:
    """What changed between two finished plans, worked out by comparing them rather than by asking a model."""
    out = []
    before, after = old["request"], new["request"]
    for field, label in (
        ("destination_city", "Destination"),
        ("origin_city", "Leaving from"),
        ("start_date", "First day"),
        ("days", "Days"),
        ("travellers", "Travellers"),
    ):
        if before[field] != after[field]:
            out.append(f"{label}: {before[field] or 'none'} to {after[field] or 'none'}")
    for key, label, name in (("flight", "Flight", "airline"), ("hotel", "Hotel", "name")):
        a, b = old.get(key), new.get(key)
        if (a or {}).get("id") != (b or {}).get("id"):
            was, now = (a[name] if a else "none"), (b[name] if b else "none")
            out.append(f"{label}: {was} to {now}" if was != now else f"{label}: another option from {now}")
    a, b = old.get("costs"), new["costs"]
    if a and a["currency"] == b["currency"] and a["total"] != b["total"]:
        out.append(f"Total: {a['total']:,.2f} to {b['total']:,.2f} {b['currency']}")

    def activities(plan: dict[str, Any]) -> set[str]:
        return {i["title"] for d in plan["days"] for i in d["items"] if i["kind"] != "flight"}

    added, removed = activities(new) - activities(old), activities(old) - activities(new)
    if added:
        out.append("Added: " + ", ".join(sorted(added)))
    if removed:
        out.append("Removed: " + ", ".join(sorted(removed)))
    before_count, after_count = (sum(len(d["items"]) for d in p["days"]) for p in (old, new))
    if not (added or removed) and before["days"] == after["days"] and before_count != after_count:
        out.append(f"Daily plan: {before_count} to {after_count} items")
    if not out and [d["items"] for d in old["days"]] != [d["items"] for d in new["days"]]:
        out.append("Times or notes in the daily plan")
    return out


def build_plan(
    draft: Draft,
    trip: TripRequest,
    results: list[dict[str, Any]],
    notices: list[str],
    rates: Rates,
    review: dict[str, Any],
) -> dict[str, Any]:
    """Join the draft with the looked-up facts. Prices and names come from tools, not from the model."""
    flights, places = options_by_id(results, "search_flights"), options_by_id(results, "search_places")
    pages, hotels = options_by_id(results, "search_web"), options_by_id(results, "search_hotels")
    weather = {d["date"]: d for r in results if r["tool"] == "get_weather" and r["status"] == "ok" for d in r["items"]}
    days = []
    for day in draft.days:
        items = []
        for it in day.items:
            row = it.model_dump()
            row["place"] = places.get(it.option_id)
            row["checked"] = it.option_id in places | flights | hotels
            items.append(row)
        days.append({"date": day.date, "title": day.title, "items": items, "weather": weather.get(day.date)})
    sources: dict[str, dict[str, Any]] = {}
    for r in results:
        if r["status"] == "ok":
            sources[r["source"]] = {
                "name": r["source"],
                "url": r.get("source_url", ""),
                "checked_at": max(r["checked_at"], sources.get(r["source"], {}).get("checked_at", "")),
            }
    costs = work_out(draft, trip, results, rates)
    for r in rates.values():
        sources[r["source"]] = {"name": r["source"], "url": r["source_url"], "checked_at": r["checked_at"]}
    return {
        "request": trip.model_dump(),
        "title": f"{trip.days} {'day' if trip.days == 1 else 'days'} in {trip.destination_city}",
        "summary": draft.summary,
        "flight": flights.get(draft.flight_id),
        "other_flights": [f for k, f in flights.items() if k != draft.flight_id],
        "hotel": hotels.get(draft.hotel_id),
        "other_hotels": [h for k, h in hotels.items() if k != draft.hotel_id],
        "costs": costs,
        "review": review,
        "days": days,
        "tips": [{"text": t.text, "page": pages.get(t.source_id)} for t in draft.tips],
        "sources": list(sources.values()),
        "notices": list(dict.fromkeys(notices)),
        "sample": any(r.get("sample") for r in [*results, *rates.values()]),
        "created_at": dt.datetime.now(dt.UTC).isoformat(),
    }
