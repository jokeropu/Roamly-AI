import { type FormEvent, useState } from "react";
import { ArrowRight, SlidersHorizontal } from "lucide-react";

const CURRENCIES = ["INR", "USD", "EUR", "GBP", "AED", "BDT", "JPY", "SGD", "AUD", "CAD"];
const NONE = { from: "", start: "", days: "", people: "", budget: "", currency: "INR" };

/** Adds the filled-in details to what the person wrote, in words that the agents read like any other request. */
export function request(text: string, d: typeof NONE) {
  const extra = [
    d.from.trim() && `From ${d.from.trim()}`,
    d.start && `Starting ${d.start}`,
    d.days && `${d.days} days`,
    d.people && `${d.people} ${d.people === "1" ? "person" : "people"}`,
    d.budget && (d.currency === "USD" ? `Budget $${d.budget}` : `Budget ${d.budget} ${d.currency}`),
  ].filter(Boolean);
  const own = text.trim();
  return extra.length ? `${own}${/[.!?]$/.test(own) ? "" : "."} ${extra.join(". ")}.` : own;
}

const today = () => new Date().toLocaleDateString("en-CA"); // year-month-day in local time

export function Composer({ initial = "", busy = false, onPlan }: { initial?: string; busy?: boolean; onPlan: (request: string) => void }) {
  const [text, setText] = useState(initial);
  const [open, setOpen] = useState(false);
  const [d, setD] = useState(NONE);
  const set = (key: keyof typeof NONE) => (e: { target: { value: string } }) => setD({ ...d, [key]: e.target.value });
  const submit = (e: FormEvent) => {
    e.preventDefault();
    onPlan(request(text, open ? d : NONE));
  };
  return (
    <form className="composer" onSubmit={submit}>
      <textarea
        id="request"
        rows={3}
        maxLength={1700}
        required
        value={text}
        onChange={(e) => setText(e.target.value)}
        placeholder="5 days in Tokyo from Delhi in April, for two people who love food and gardens"
      />
      {open && (
        <div className="details" id="trip-details">
          <label>Leaving from<input maxLength={80} value={d.from} onChange={set("from")} placeholder="Delhi" /></label>
          <label>First day<input type="date" min={today()} value={d.start} onChange={set("start")} /></label>
          <label>Days<input type="number" min={1} max={14} value={d.days} onChange={set("days")} placeholder="5" /></label>
          <label>People<input type="number" min={1} max={9} value={d.people} onChange={set("people")} placeholder="2" /></label>
          <div className="budget">
            <label>Budget<input type="number" min={1} max={99999999} value={d.budget} onChange={set("budget")} placeholder="90000" /></label>
            <label><span className="hidden-label">Currency</span>
              <select value={d.currency} onChange={set("currency")}>{CURRENCIES.map((c) => <option key={c}>{c}</option>)}</select>
            </label>
          </div>
        </div>
      )}
      <div className="composer-foot">
        <button type="button" className="ghost" aria-expanded={open} aria-controls="trip-details" onClick={() => setOpen(!open)}>
          <SlidersHorizontal aria-hidden />{open ? "Hide details" : "Add details"}
        </button>
        <button type="submit" disabled={busy || !text.trim()}>{busy ? "Starting…" : "Plan my trip"}<ArrowRight aria-hidden /></button>
      </div>
    </form>
  );
}
