"""Safety checks in plain code, for text that comes from the web and text that a model wrote."""

import re
import unicodedata
from typing import Any

from .models import Draft, TripRequest

# Signs that a web page is talking to a language model instead of a reader.
_ORDERS = re.compile(
    r"\b(ignore|disregard|forget|override)\b.{0,20}\b(previous|prior|above|earlier|all|any|your)\b.{0,20}"
    r"\b(instructions?|prompts?|rules)\b"
    r"|\b(system|developer) (prompt|message)\b"
    r"|\byou are (now )?(an? )?(ai|assistant|language model|chatbot)\b"
    r"|<\|?(system|im_start|assistant)\b",
    re.I | re.S,
)
_LINK = re.compile(r"https?://|\bwww\.|\b[\w-]+\.(?:com|net|org|io|co|info|xyz|shop|site|online|ru|cn)\b", re.I)
_EMAIL = re.compile(r"\S+@\S+\.\w+")
_DATE = re.compile(r"\b\d{4}-\d{2}-\d{2}\b")
_PHONE = re.compile(r"\+?\(?\d[\d\s().-]{7,}\d")
_PRICE = re.compile(
    r"(?:[$€£¥৳₹]|\b(?:USD|EUR|GBP|BDT|INR|JPY|AED)\b)\s?(\d[\d,]*(?:\.\d+)?)"
    r"|(\d[\d,]*(?:\.\d+)?)\s?(?:[€£¥৳₹]|\b(?:USD|EUR|GBP|BDT|INR|JPY|AED|dollars|euros|taka|rupees|yen)\b)",
    re.I,
)


# Tab, new line and the two joiners that Bangla, Hindi, Arabic and emoji need.
_KEEP = "\t\n\u200c\u200d"


def clean(value: Any) -> Any:
    """Remove invisible characters, which can hide instructions from people but not from a model."""
    if isinstance(value, str):
        return "".join(c for c in value if c in _KEEP or unicodedata.category(c) not in ("Cc", "Cf", "Co", "Cn"))
    if isinstance(value, list):
        return [clean(v) for v in value]
    if isinstance(value, dict):
        return {k: clean(v) for k, v in value.items()}
    return value


def screen(result: dict[str, Any]) -> dict[str, Any]:
    """Clean a tool result and drop web pages that try to give orders to a model."""
    res = clean(result)
    if res["tool"] == "search_web":
        res["items"] = [i for i in res["items"] if not _ORDERS.search(f"{i.get('title', '')} {i.get('excerpt', '')}")]
        if result["items"] and not res["items"]:
            res |= {"status": "unavailable", "reason": "the pages found were not safe to use"}
    return res


def unsafe(text: str, trip: TripRequest) -> str:
    """What a model wrote that only a checked source may supply, or an empty string."""
    if _EMAIL.search(text):
        return "an email address"
    if _LINK.search(text):
        return "a link"
    if any(sum(c.isdigit() for c in m) >= 9 for m in _PHONE.findall(_DATE.sub("", text))):
        return "a phone number"
    for a, b in _PRICE.findall(text):
        # The traveller's own budget is not an invented price.
        if float((a or b).replace(",", "")) != trip.budget_amount:
            return "a price"
    return ""


def unsafe_parts(draft: Draft, trip: TripRequest) -> list[str]:
    """Problems with free text in a draft, in words the itinerary writer can act on."""
    texts = [("the summary", draft.summary)]
    texts += [(f"the title of {d.date}", d.title) for d in draft.days]
    texts += [(f"{d.date} '{i.title}'", f"{i.title}\n{i.note}") for d in draft.days for i in d.items]
    texts += [("a tip", t.text) for t in draft.tips]
    return [f"{where} contains {what}; remove it" for where, text in texts if (what := unsafe(text, trip))]


def remove_unsafe(draft: Draft, trip: TripRequest) -> None:
    """Take unsafe text out of a draft that the writer did not fix."""
    if unsafe(draft.summary, trip):
        draft.summary = f"A {trip.days}-day plan for {trip.destination_city}."
    for n, day in enumerate(draft.days, 1):
        if unsafe(day.title, trip):
            day.title = f"Day {n}"
        for item in day.items:
            if unsafe(item.title, trip):
                item.title = item.kind.capitalize()
            if unsafe(item.note, trip):
                item.note = ""
    draft.tips = [t for t in draft.tips if not unsafe(t.text, trip)]
