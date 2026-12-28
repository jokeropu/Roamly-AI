import { lazy, Suspense } from "react";
import { BedDouble, CalendarDays, Cloud, CloudRain, Landmark, MapPin, Plane, Sun, TrainFront, Users, Utensils, Wallet } from "lucide-react";
import type { Costs, Flight, Hotel, Plan, Weather } from "./api";

const DayMap = lazy(() => import("./DayMap"));

export const day = (iso: string) =>
  new Date(`${iso}T00:00:00Z`).toLocaleDateString(undefined, { weekday: "short", day: "numeric", month: "short", timeZone: "UTC" });
const time = (iso: string) => new Date(iso).toLocaleString(undefined, { dateStyle: "medium", timeStyle: "short" });
const money = (n: number, currency: string, digits = 0) => {
  try {
    return new Intl.NumberFormat(currency === "INR" ? "en-IN" : undefined, { style: "currency", currency, minimumFractionDigits: digits, maximumFractionDigits: digits }).format(n);
  } catch {
    return `${n} ${currency}`;
  }
};

/** A price in the currency of the plan's total. Without an exchange rate it stays as the source gave it. */
function price(n: number, currency: string, c?: Costs) {
  const rate = c && currency !== c.currency && c.rates.find((r) => r.from === currency && r.to === c.currency)?.rate;
  return rate ? money(n * rate, c.currency) : money(n, currency);
}

/** Links come from outside services, so only web addresses are made clickable. */
function Out({ url, children }: { url: string; children: string }) {
  return /^https?:\/\//.test(url) ? <a href={url} target="_blank" rel="noopener noreferrer">{children}</a> : <>{children}</>;
}

function weatherText(w: Weather) {
  const range = `${Math.round(w.min_c)} to ${Math.round(w.max_c)}°C`;
  if (w.kind === "last_year") return `Last year: ${range}${w.rain_mm !== undefined ? `, ${Math.round(w.rain_mm)} mm rain` : ""}`;
  return range + (w.rain_chance === undefined ? "" : `, ${Math.round(w.rain_chance)}% rain`);
}

/** "2027-04-10 08:30" becomes a time and a day. Anything else is shown as it came. */
function moment(text: string) {
  const m = /^(\d{4}-\d{2}-\d{2})[ T](\d{2}:\d{2})/.exec(text);
  return m ? { time: m[2]!, date: day(m[1]!) } : { time: text, date: "" };
}

function FlightRow({ f, c }: { f: Flight; c?: Costs }) {
  const [leave, arrive] = [moment(f.depart_at), moment(f.arrive_at)];
  const length = `${Math.floor(f.minutes / 60)}h ${f.minutes % 60}m`;
  return (
    <div className="ticket">
      <div className="legs">
        <div><strong>{f.from}</strong><time>{leave.time}</time><span className="quiet">{leave.date}</span></div>
        <div className="way"><span>{length}</span><i><Plane aria-hidden /></i><span>{f.stops === 0 ? "direct" : `${f.stops} ${f.stops === 1 ? "stop" : "stops"}`}</span></div>
        <div><strong>{f.to}</strong><time>{arrive.time}</time><span className="quiet">{arrive.date}</span></div>
      </div>
      <div className="stub">
        <span>{f.airline} <span className="quiet">{f.numbers}</span></span>
        <strong>{price(f.price, f.currency, c)}</strong>
        <span className="quiet">{f.round_trip ? "return" : "one way"}, {f.price_covers}</span>
      </div>
    </div>
  );
}

function HotelRow({ h, c }: { h: Hotel; c?: Costs }) {
  const facts = [
    h.stars ? `${h.stars} stars` : "",
    h.rating ? `rated ${h.rating.toFixed(1)}` : "",
    h.room,
    h.board,
    h.refundable ? "refundable" : "not refundable",
  ].filter(Boolean);
  return (
    <div className="ticket">
      <div className="stay">
        <strong>{h.name}</strong>
        <span className="quiet">{h.address}</span>
        <ul className="facts">{facts.map((x) => <li key={x}>{x}</li>)}</ul>
      </div>
      <div className="stub">
        <span>{h.nights} {h.nights === 1 ? "night" : "nights"}, {h.rooms} {h.rooms === 1 ? "room" : "rooms"}</span>
        <strong>{price(h.total, h.currency, c)}</strong>
        {h.pay_at_hotel > 0 && <span className="quiet">plus {h.fee_currency ? "about " : ""}{price(h.pay_at_hotel, h.currency, c)} at the hotel{h.fee_currency ? `, charged in ${h.fee_currency}` : ""}</span>}
      </div>
    </div>
  );
}

/** The trip in one line, under its title. */
export function Facts({ plan }: { plan: Plan }) {
  const first = plan.days[0], last = plan.days.at(-1);
  const total = plan.costs && plan.costs.lines.length > 0 ? plan.costs : null;
  return (
    <ul className="trip-facts">
      {first && last && <li><CalendarDays aria-hidden />{day(first.date)}{last !== first && ` to ${day(last.date)}`}</li>}
      {plan.flight && <li><Users aria-hidden />{plan.flight.price_covers}</li>}
      {total && <li><Wallet aria-hidden />{money(total.total, total.currency)}{total.missing.length > 0 && " so far"}</li>}
    </ul>
  );
}

const KINDS: Record<string, typeof Plane> = { flight: Plane, meal: Utensils, transport: TrainFront, activity: Landmark, rest: BedDouble };

function Kind({ kind }: { kind: string }) {
  const Icon = KINDS[kind] ?? MapPin;
  return <span className={`dot ${kind}`}><Icon aria-hidden /></span>;
}

function WeatherLine({ w }: { w: Weather }) {
  const wet = w.kind === "last_year" ? (w.rain_mm ?? 0) >= 1 : (w.rain_chance ?? 0) >= 50;
  const Icon = wet ? CloudRain : (w.rain_chance ?? 0) >= 25 ? Cloud : Sun;
  return <p className="weather"><Icon aria-hidden />{weatherText(w)}</p>;
}

/** How much of the counted total each line takes. The table below has the numbers. */
function Share({ c }: { c: Costs }) {
  const parts = c.lines.filter((l) => (l.amount ?? 0) > 0);
  const whole = Math.max(c.budget ?? 0, c.total);
  if (parts.length === 0 || whole <= 0) return null;
  return (
    <div className="split" aria-hidden="true">
      {parts.map((l) => <i key={l.kind} className={l.kind} style={{ flexGrow: l.amount! / whole }} />)}
      {whole > c.total && <i className="left" style={{ flexGrow: (whole - c.total) / whole }} />}
    </div>
  );
}

function CostTable({ c }: { c: Costs }) {
  const over = c.budget !== null && (c.left ?? 0) < 0;
  return (
    <section id="costs">
      <h2>Costs</h2>
      <Share c={c} />
      <table className="costs">
        <tbody>
          {c.lines.map((l) => (
            <tr key={l.kind}>
              <th scope="row">
                {(l.amount ?? 0) > 0 && <i className={`key ${l.kind}`} aria-hidden="true" />}{l.label}
              </th>
              <td>{l.amount === null ? "Not converted" : money(l.amount, c.currency, 2)}</td>
            </tr>
          ))}
        </tbody>
        <tfoot>
          <tr>
            <th scope="row">{c.missing.length ? "Total so far" : "Total"}</th>
            <td>{money(c.total, c.currency, 2)}</td>
          </tr>
          {c.budget !== null && (
            <tr className={over ? "over" : ""}>
              <th scope="row">{over ? "Over your budget by" : `Left from your ${money(c.budget, c.currency)} budget`}</th>
              <td>{money(Math.abs(c.left ?? 0), c.currency, 2)}</td>
            </tr>
          )}
        </tfoot>
      </table>
      {c.missing.length > 0 && <p className="warn">Not in this total: {c.missing.join("; ")}.</p>}
      <p className="quiet">
        {!c.estimate && c.not_counted}
        {!c.estimate && c.budget !== null && !over && ` You have ${money(c.left_per_person_per_day ?? 0, c.currency)} per person per day for them.`}
        {c.budget_note && ` ${c.budget_note}`}
        {c.rates.filter((r) => !c.budget_note?.includes(`1 ${r.from} =`)).map((r) => ` 1 ${r.from} = ${Number(r.rate.toPrecision(6))} ${r.to} on ${r.date}.`)}
      </p>
      {c.estimate && <Estimate c={c} e={c.estimate} />}
    </section>
  );
}

/** Food, local transport and tickets. They stay out of the total above, because nobody looked them up. */
function Estimate({ c, e }: { c: Costs; e: NonNullable<Costs["estimate"]> }) {
  const left = c.budget === null ? null : c.budget - c.total - e.total;
  return (
    <>
      <h3>Rough guess for the rest</h3>
      <p className="quiet">The AI guessed these amounts for everyone on the trip. They were not looked up, so real prices can differ a lot.{e.note && ` ${e.note}`}</p>
      <table className="costs estimate">
        <tbody>
          {e.lines.map((l) => <tr key={l.label}><th scope="row">{l.label}</th><td>about {money(l.amount, c.currency)}</td></tr>)}
        </tbody>
        <tfoot>
          <tr><th scope="row">{c.missing.length ? "Everything so far" : "Whole trip"}</th><td>about {money(c.total + e.total, c.currency)}</td></tr>
          {left !== null && (
            <tr className={left < 0 ? "over" : ""}>
              <th scope="row">{left < 0 ? "Over your budget by" : "Then left from your budget"}</th>
              <td>about {money(Math.abs(left), c.currency)}</td>
            </tr>
          )}
        </tfoot>
      </table>
    </>
  );
}

/** Says which part is not real, because a plan can mix real flights with a hotel from a test account. */
function sampleNote(plan: Plan) {
  const made = plan.sources.filter((s) => /^Sample data|\(test data\)$/.test(s.name));
  return made.length === 1 && made[0]?.name.startsWith("Nuitee")
    ? "The hotels and their prices are test data, and so is that part of the total. Do not book a hotel from this plan."
    : "This plan uses sample data. Do not book from it.";
}

export function PlanView({ plan }: { plan: Plan }) {
  const hasMap = plan.days.some((d) => d.items.some((i) => i.place?.lat || i.place?.lon));
  const hasCosts = !!plan.costs && plan.costs.lines.length > 0;
  const parts = [
    plan.flight && ["flights", "Flights"],
    plan.hotel && ["hotel", "Hotel"],
    hasCosts && ["costs", "Costs"],
    ["days", "Days"],
    hasMap && ["map", "Map"],
    plan.tips.length > 0 && ["tips", "Tips"],
  ].filter((p) => !!p);
  return (
    <article className="plan">
      <nav className="parts no-print" aria-label="Parts of the plan">{parts.map(([id, name]) => <a key={id} href={`#${id}`}>{name}</a>)}</nav>
      {plan.sample && (
        <p className="banner" role="note">{sampleNote(plan)}</p>
      )}
      <p className="lead">{plan.summary}</p>
      {plan.differences && (
        <section className="changed">
          <h2>What changed</h2>
          {plan.differences.length > 0
            ? <ul>{plan.differences.map((d) => <li key={d}>{d}</li>)}</ul>
            : <p className="warn">Nothing in the plan changed. Try asking in another way.</p>}
        </section>
      )}
      {(plan.notices.length > 0 || (plan.review && (!plan.review.done || plan.review.problems.length > 0))) && (
        <section className="notices">
          <h2>Worth knowing</h2>
          <ul>
            {plan.review && !plan.review.done && <li>The reviewer agent could not finish, so check this plan with extra care.</li>}
            {plan.review?.problems.map((p) => <li key={p}>{p}</li>)}
            {plan.notices.map((n) => <li key={n}>{n}</li>)}
          </ul>
        </section>
      )}

      {plan.flight && (
        <section id="flights">
          <h2>Flights</h2>
          <FlightRow f={plan.flight} c={plan.costs} />
          <p className="quiet">
            <Out url={plan.flight.source_url}>{plan.flight.source}</Out>, checked {time(plan.flight.checked_at)}. Prices can change.
          </p>
          {plan.other_flights.length > 0 && (
            <details>
              <summary>{plan.other_flights.length} other {plan.other_flights.length === 1 ? "option" : "options"}</summary>
              {plan.other_flights.map((f) => <FlightRow key={f.id} f={f} c={plan.costs} />)}
            </details>
          )}
        </section>
      )}

      {plan.hotel && (
        <section id="hotel">
          <h2>Hotel</h2>
          <HotelRow h={plan.hotel} c={plan.costs} />
          <p className="quiet">
            <Out url={plan.hotel.source_url}>{plan.hotel.source}</Out>, checked {time(plan.hotel.checked_at)}. Prices can change.
          </p>
          {!!plan.other_hotels?.length && (
            <details>
              <summary>{plan.other_hotels.length} other {plan.other_hotels.length === 1 ? "hotel" : "hotels"}</summary>
              {plan.other_hotels.map((h) => <HotelRow key={h.id} h={h} c={plan.costs} />)}
            </details>
          )}
        </section>
      )}

      {hasCosts && <CostTable c={plan.costs!} />}

      <section id="days">
        <h2>Day by day</h2>
        <div className="days">
          {plan.days.map((d, n) => (
            <section key={d.date} className="day">
              <header>
                <h3><span className="count">Day {n + 1}</span> {day(d.date)}</h3>
                {d.title !== `Day ${n + 1}` && <p>{d.title}</p>}
                {d.weather && <WeatherLine w={d.weather} />}
              </header>
              <ol>
                {d.items.map((it, i) => (
                  <li key={i}>
                    <time>{it.start}</time>
                    <Kind kind={it.kind} />
                    <div>
                      <strong>{it.title}</strong>
                      {it.place && <span className="quiet">{it.place.address || it.place.about}</span>}
                      {it.note && <span>{it.note}</span>}
                      {!it.checked && <span className="quiet">Suggestion, not looked up</span>}
                    </div>
                  </li>
                ))}
                {n === plan.days.length - 1 && plan.flight?.round_trip && (
                  <li>
                    <time>Later</time>
                    <Kind kind="flight" />
                    <div>
                      <strong>Flight home, {plan.flight.to} to {plan.flight.from}</strong>
                      <span>It is part of the return price. Roamly does not know its time, so pick one that fits this day when you book.</span>
                    </div>
                  </li>
                )}
              </ol>
            </section>
          ))}
        </div>
      </section>

      {hasMap && <Suspense fallback={null}><DayMap days={plan.days} /></Suspense>}

      {plan.tips.length > 0 && (
        <section id="tips">
          <h2>Good to know</h2>
          <ul className="tips">{plan.tips.map((t, i) => (
            <li key={i}>{t.text} {t.page && <span className="quiet">(<Out url={t.page.url}>{t.page.title}</Out>)</span>}</li>
          ))}</ul>
        </section>
      )}
      {plan.team && (
        <section>
          <h2>Who worked on this plan</h2>
          <p>The supervisor agent chose these specialists: {plan.team.agents.join(", ").toLowerCase()}.{plan.team.reason && ` Its reason: “${plan.team.reason}”`}</p>
        </section>
      )}
      <section>
        <h2>Sources</h2>
        <ul className="sources">{plan.sources.map((s) => (
          <li key={s.name}><Out url={s.url}>{s.name}</Out> <span className="quiet">checked {time(s.checked_at)}</span></li>
        ))}</ul>
      </section>
    </article>
  );
}
