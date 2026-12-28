"""Typed data that passes between agents."""

import datetime as dt
import re
from typing import Literal

from pydantic import BaseModel, Field, field_validator
from pydantic.json_schema import SkipJsonSchema

MAX_DAYS = 14
Agent = Literal["flights", "stays", "weather", "activities"]
Category = Literal["sights", "museums", "food", "nature", "shopping", "entertainment"]


class TripRequest(BaseModel):
    """What the traveller asked for. Leave a field empty when they did not say."""

    on_topic: bool = Field(description="True only for a request to plan a trip that is legal and safe")
    destination_city: str = Field("", description="Main city. If only a country is given, its best-known city")
    destination_country: str = ""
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
    currency: str = Field("USD", description="Three-letter code of the budget, or USD")
    interests: list[str] = Field(default_factory=list)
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
        return v if re.fullmatch(r"[A-Z]{3}", v) else "USD"

    @field_validator("travellers")
    @classmethod
    def _travellers(cls, v: int) -> int:
        return min(max(v, 1), 9)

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
    reason: str = Field(description="One short sentence")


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


class Draft(BaseModel):
    """A day-by-day plan that refers to options by ID."""

    summary: str = Field(description="Two sentences on the trip")
    flight_id: str = Field("", description="ID of the best flight option, or empty if there are none")
    hotel_id: str = Field("", description="ID of the best hotel option, or empty if there are none")
    days: list[Day]
    tips: list[Tip] = Field(default_factory=list)


class Review(BaseModel):
    """A second look at a draft."""

    problems: list[str] = Field(
        description="Specific problems in plain words, most serious first. Empty if there are none"
    )
