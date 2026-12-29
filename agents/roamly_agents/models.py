"""Typed data that passes between agents."""

import datetime as dt
import re
from typing import Literal

from pydantic import BaseModel, Field, field_validator
from pydantic.json_schema import SkipJsonSchema

MAX_DAYS = 14
# Every price is shown in this currency, also when the budget was given in another one.
CURRENCY = "INR"
Agent = Literal["flights", "stays", "weather", "activities"]
Category = Literal["sights", "museums", "beaches", "food", "nature", "shopping", "entertainment"]

MARKET = r"\b(?:market|bazaar|souk)"

_DIETS = {
    diet: re.compile(rf"(?<!non[ -])(?<!not )\b(?:{words})\b", re.I)
    for diet, words in (
        ("vegan", "vegan|plant[ -]based"),
        ("vegetarian", "vegetarians?|veggie|veg|jain(?= (?:food|meals?|diet))"),
        ("halal", "halal"),
        ("kosher", "kosher"),
    )
}


class TripRequest(BaseModel):
    """What the traveller asked for. Leave a field empty when they did not say."""

    on_topic: bool = Field(
        description="True for every request to plan a trip, also when the destination, dates or other details are "
        "missing, because the app asks for those. False for anything else, and for a trip that is illegal or unsafe"
    )
    harmful: bool = Field(False, description="True only when the text is about something illegal or unsafe")
    destination_city: str = Field(
        "",
        description="Main city or town to stay in, in its usual English spelling. If only a country, region or island "
        "is given, its best-known town for visitors",
    )
    destination_country: str = Field("", description="Usual English name")
    local_currency: str = Field(
        "",
        description="Three-letter code of the official money of destination_country, from your own knowledge, such as "
        "JPY for Japan. It has nothing to do with the budget",
    )
    destination_lat: float = Field(0, description="Rough latitude of destination_city, from your own knowledge")
    destination_lon: float = Field(0, description="Rough longitude of destination_city, from your own knowledge")
    origin_city: str = Field("", description="Where the traveller starts. If only a country is given, its main city")
    origin_country: str = ""
    wants_flights: bool = Field(True, description="False only if the traveller says flights are not needed")
    wants_hotel: bool = Field(True, description="False only if the traveller already has somewhere to stay")
    start_date: str = Field("", description="YYYY-MM-DD, only if the traveller gave a date that fixes it")
    days: int = Field(0, description="Trip length in days, or 0 if not given")
    travellers: int = Field(
        1,
        description="Everyone who travels, including the writer. A couple or honeymoon is 2 even without a number",
    )
    budget_amount: float = Field(0, description="Total budget, or 0 if not given")
    currency: str = Field(
        CURRENCY,
        description=f"Three-letter code of the budget as the traveller wrote it, such as USD for $. {CURRENCY} if they "
        "name none. Never convert it",
    )
    interests: list[str] = Field(
        default_factory=list, description="What the traveller likes to see and do. A diet belongs in needs instead"
    )
    needs: list[str] = Field(default_factory=list, description="Diet, access, pace or other requirements")
    assumptions: list[str] = Field(
        default_factory=list,
        description="Short sentences on anything assumed, such as a city chosen for a country",
    )
    # Filled in by code, so it is left out of the format that models are given.
    changes: SkipJsonSchema[list[str]] = Field(default_factory=list)

    @field_validator("currency")
    @classmethod
    def _currency(cls, v: str) -> str:
        v = v.strip().upper()
        return v if re.fullmatch(r"[A-Z]{3}", v) else CURRENCY

    @field_validator("local_currency")
    @classmethod
    def _local_currency(cls, v: str) -> str:
        v = v.strip().upper()
        return v if re.fullmatch(r"[A-Z]{3}", v) else ""

    @field_validator("travellers")
    @classmethod
    def _travellers(cls, v: int) -> int:
        return min(max(v, 1), 9)

    @property
    def only_lacks_a_place(self) -> bool:
        """Models tend to turn down a trip without a destination, although its other details show what it is."""
        details = (self.days, self.start_date, self.origin_city)
        return not self.harmful and not self.destination_city and sum(map(bool, details)) >= 2

    @property
    def near(self) -> dict[str, float]:
        """Tells apart towns with the same name. It is only a hint, so a bad one is left out."""
        lat, lon = self.destination_lat, self.destination_lon
        ok = (lat or lon) and abs(lat) <= 90 and abs(lon) <= 180
        return {"near_lat": lat, "near_lon": lon} if ok else {}

    @property
    def wanted(self) -> list[Category]:
        """Kinds of place that the traveller named and that are not in every search."""
        said = ". ".join([*self.interests, *self.changes])
        kinds: tuple[tuple[Category, str], ...] = (("beaches", "beach"), ("shopping", MARKET))
        return [kind for kind, word in kinds if re.search(word, said, re.I)]

    @property
    def diet(self) -> str:
        """The strictest diet that place search knows, or an empty string."""
        # Models sometimes file "vegetarian food" under interests.
        wishes = ". ".join([*self.needs, *self.interests])
        return next((diet for diet, words in _DIETS.items() if words.search(wishes)), "")

    @property
    def place(self) -> str:
        return ", ".join(p for p in (self.destination_city, self.destination_country) if p)

    @property
    def origin(self) -> str:
        return ", ".join(p for p in (self.origin_city, self.origin_country) if p)

    @property
    def needs_hotel(self) -> bool:
        return self.wants_hotel and self.days > 1

    def dates(self) -> list[str]:
        first = dt.date.fromisoformat(self.start_date)
        return [(first + dt.timedelta(days=i)).isoformat() for i in range(self.days)]

    def missing(self, today: dt.date) -> list[str]:
        """Details a plan cannot do without. Plain code decides this, not the model."""
        out = []
        if not self.destination_city:
            out.append("destination")
        try:
            if dt.date.fromisoformat(self.start_date) < today:
                out.append("start_date")
        except ValueError:
            out.append("start_date")
        if not 1 <= self.days <= MAX_DAYS:
            out.append("days")
        if self.wants_flights and not self.origin_city:
            out.append("origin")
        return out


class AgentChoice(BaseModel):
    """Which specialists should work on this trip."""

    flights: bool
    stays: bool
    weather: bool
    activities: bool
    reason: str = Field(
        description="One short sentence to the traveller: why these specialists fit this trip, and why any is left "
        "out. They only find and compare options, so never say that they book or arrange anything"
    )


class Revision(BaseModel):
    """What the traveller wants changed in a plan they have seen."""

    on_topic: bool = Field(description="True only for a change to this trip that is legal and safe")
    trip: TripRequest = Field(description="The whole request after the change. Copy every field that stays the same")
    search_again: list[Agent] = Field(
        default_factory=list, description="Specialists whose current options cannot satisfy the change"
    )


class Item(BaseModel):
    start: str = Field(description="HH:MM, 24-hour")
    end: str = Field(description="HH:MM, 24-hour")
    title: str
    kind: Literal["flight", "activity", "meal", "transport", "rest"]
    option_id: str = Field("", description="ID of the flight or place used, or empty")
    note: str = ""


class Day(BaseModel):
    date: str
    title: str
    items: list[Item]


class Tip(BaseModel):
    text: str
    source_id: str = Field("", description="ID of the web page that supports it, or empty")


class Ticket(BaseModel):
    option_id: str = Field(description="ID of a place in this plan")
    price: int = Field(description="Its usual full price for one adult from abroad, or 0 when entry is free")


class Estimates(BaseModel):
    """Rough guesses for one person, all in the trip's local_currency. They are shown apart from looked-up prices."""

    food_per_day: int = Field(0, description="Meals and drinks for one day, for restaurants that suit the trip")
    transport_per_day: int = Field(0, description="Local transport for one day, without the flights")
    tickets: list[Ticket] = Field(
        default_factory=list,
        description="One for each sight and museum in this plan. When one ticket covers two places, the second is 0",
    )


class Draft(BaseModel):
    """A day-by-day plan that refers to options by ID."""

    summary: str = Field(description="Two sentences on the trip")
    flight_id: str = Field("", description="ID of the best flight option, or empty if there are none")
    hotel_id: str = Field("", description="ID of the best hotel option, or empty if there are none")
    days: list[Day]
    tips: list[Tip] = Field(default_factory=list)
    estimates: Estimates = Field(default_factory=Estimates)


Weekday = Literal["Monday", "Tuesday", "Wednesday", "Thursday", "Friday", "Saturday", "Sunday"]


class PlaceHours(BaseModel):
    id: str
    closed_on: list[Weekday] = Field(default_factory=list, description="Weekdays when it is closed all day")
    opens: str = Field("", description="HH:MM when it usually opens, or empty when you are not sure")
    last_entry: str = Field(
        "", description="HH:MM after which visitors are usually not let in, or empty when you are not sure"
    )
    no_visitors: bool = Field(
        False, description="True when it has been shut to visitors for a long time, such as for years of renovation"
    )


class OpeningHours(BaseModel):
    """When places usually let visitors in."""

    places: list[PlaceHours] = Field(
        description="Only places with a closing day, hours or a long closure that you are sure of"
    )


class Review(BaseModel):
    """A second look at a draft."""

    problems: list[str] = Field(
        description="Specific problems in plain words, most serious first. Empty if there are none"
    )
