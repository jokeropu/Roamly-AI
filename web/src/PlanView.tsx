import { lazy, Suspense } from "react";
import type { Costs, Flight, Hotel, Plan, Weather } from "./api";

const DayMap = lazy(() => import("./DayMap"));

export const day = (iso: string) =>
  new Date(`${iso}T00:00:00Z`).toLocaleDateString(undefined, { weekday: "short", day: "numeric", month: "short", timeZone: "UTC" });
const time = (iso: string) => new Date(iso).toLocaleString(undefined, { dateStyle: "medium", timeStyle: "short" });
const money = (n: number, currency: string, digits = 0) => {
  try {
    return new Intl.NumberFormat(undefined, { style: "currency", currency, minimumFractionDigits: digits, maximumFractionDigits: digits }).format(n);
  } catch {
    return `${n} ${currency}`;
  }
};

/** Links come from outside services, so only web addresses are made clickable. */
function Out({ url, children }: { url: string; children: string }) {
  return /^https?:\/\//.test(url) ? <a href={url} target="_blank" rel="noopener noreferrer">{children}</a> : <>{children}</>;
}

function weatherText(w: Weather) {
  const range = `${Math.round(w.min_c)} to ${Math.round(w.max_c)}°C`;
  if (w.kind === "last_year") return `Last year: ${range}${w.rain_mm !== undefined ? `, ${Math.round(w.rain_mm)} mm rain` : ""}`;
  return range + (w.rain_chance === undefined ? "" : `, ${Math.round(w.rain_chance)}% rain`);
}

function FlightRow({ f }: { f: Flight }) {
  return (
    <div className="flight">
      <div>
        <strong>{f.from} to {f.to}</strong> <span className="quiet">{f.airline} · {f.numbers}</span>
        <div>
          Leaves {f.depart_at}, arrives {f.arrive_at} · {Math.floor(f.minutes / 60)}h {f.minutes % 60}m ·{" "}
          {f.stops === 0 ? "direct" : `${f.stops} ${f.stops === 1 ? "stop" : "stops"}`}
        </div>
      </div>
      <div className="price">
        <strong>{money(f.price, f.currency)}</strong>
        <span className="quiet">{f.round_trip ? "return" : "one way"}, {f.price_covers}</span>
      </div>
    </div>
  );
}

function HotelRow({ h }: { h: Hotel }) {
  const facts = [
    h.stars ? `${h.stars} stars` : "",
    h.rating ? `rated ${h.rating.toFixed(1)}` : "",
    h.room,
    h.board,
    h.refundable ? "refundable" : "not refundable",
  ].filter(Boolean);
  return (
    <div className="flight">
      <div>
        <strong>{h.name}</strong> <span className="quiet">{h.address}</span>
        <div>{facts.join(" · ")}</div>
      </div>
      <div className="price">
        <strong>{money(h.total, h.currency)}</strong>
        <span className="quiet">
          {h.nights} {h.nights === 1 ? "night" : "nights"}, {h.rooms} {h.rooms === 1 ? "room" : "rooms"}
        </span>
        {h.pay_at_hotel > 0 && <span className="quiet">plus {h.fee_currency ? "about " : ""}{money(h.pay_at_hotel, h.currency)} at the hotel{h.fee_currency ? `, charged in ${h.fee_currency}` : ""}</span>}
      </div>
    </div>
  );
}

function CostTable({ c }: { c: Costs }) {
  const over = c.budget !== null && (c.left ?? 0) < 0;
  return (
    <section>
      <h2>Costs</h2>
      <table className="costs">
        <tbody>
          {c.lines.map((l) => (
            <tr key={l.kind}>
              <th scope="row">
                {l.label}
                {l.original && <span className="quiet"> {money(l.original.amount, l.original.currency, 2)}</span>}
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
        {c.not_counted}
        {c.budget !== null && !over && ` You have ${money(c.left_per_person_per_day ?? 0, c.currency)} per person per day for them.`}
        {c.rates.map((r) => ` 1 ${r.from} = ${Number(r.rate.toPrecision(6))} ${r.to} on ${r.date}.`)}
      </p>
    </section>
  );
}

export function PlanView({ plan }: { plan: Plan }) {
  const hasMap = plan.days.some((d) => d.items.some((i) => i.place?.lat || i.place?.lon));
  return (
    <article>
      {plan.sample && (
        <p className="banner" role="note">This plan uses sample data. Do not book from it.</p>
      )}
      <p className="lead">{plan.summary}</p>
      {plan.differences && (
        <section>
          <h2>What changed</h2>
          {plan.differences.length > 0
            ? <ul>{plan.differences.map((d) => <li key={d}>{d}</li>)}</ul>
            : <p className="warn">Nothing in the plan changed. Try asking in another way.</p>}
        </section>
      )}
      {plan.notices.length > 0 && <ul className="notices">{plan.notices.map((n) => <li key={n}>{n}</li>)}</ul>}

      {plan.review && !plan.review.done && <p className="warn">The reviewer agent could not finish, so check this plan with extra care.</p>}
      {!!plan.review?.problems.length && (
        <section className="warn">
          <h2>Worth checking</h2>
          <ul>{plan.review.problems.map((p) => <li key={p}>{p}</li>)}</ul>
        </section>
      )}

      {plan.flight && (
        <section>
          <h2>Flights</h2>
          <FlightRow f={plan.flight} />
          <p className="quiet">
            <Out url={plan.flight.source_url}>{plan.flight.source}</Out>, checked {time(plan.flight.checked_at)}. Prices can change.
          </p>
          {plan.other_flights.length > 0 && (
            <details>
              <summary>{plan.other_flights.length} other {plan.other_flights.length === 1 ? "option" : "options"}</summary>
              {plan.other_flights.map((f) => <FlightRow key={f.id} f={f} />)}
            </details>
          )}
        </section>
      )}

      {plan.hotel && (
        <section>
          <h2>Hotel</h2>
          <HotelRow h={plan.hotel} />
          <p className="quiet">
            <Out url={plan.hotel.source_url}>{plan.hotel.source}</Out>, checked {time(plan.hotel.checked_at)}. Prices can change.
          </p>
          {!!plan.other_hotels?.length && (
            <details>
              <summary>{plan.other_hotels.length} other {plan.other_hotels.length === 1 ? "hotel" : "hotels"}</summary>
              {plan.other_hotels.map((h) => <HotelRow key={h.id} h={h} />)}
            </details>
          )}
        </section>
      )}

      {plan.costs && plan.costs.lines.length > 0 && <CostTable c={plan.costs} />}

      <section>
        <h2>Day by day</h2>
        <div className="days">
          {plan.days.map((d, n) => (
            <section key={d.date} className="day">
              <h3>{day(d.date)}<span>{d.title}</span></h3>
              {d.weather && <p className="quiet">{weatherText(d.weather)}</p>}
              <ol>
                {d.items.map((it, i) => (
                  <li key={i} className={it.kind}>
                    <time>{it.start}</time>
                    <div>
                      <strong>{it.title}</strong>
                      {it.place && <span className="quiet">{it.place.address || it.place.about}</span>}
                      {it.note && <span>{it.note}</span>}
                      {!it.checked && <span className="quiet">Suggestion, not looked up</span>}
                    </div>
                  </li>
                ))}
                {n === plan.days.length - 1 && plan.flight?.round_trip && (
                  <li className="flight">
                    <time>Later</time>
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
        <section>
          <h2>Good to know</h2>
          <ul>{plan.tips.map((t, i) => (
            <li key={i}>{t.text} {t.page && <span className="quiet">(<Out url={t.page.url}>{t.page.title}</Out>)</span>}</li>
          ))}</ul>
        </section>
      )}
      <section>
        <h2>Sources</h2>
        <ul>{plan.sources.map((s) => (
          <li key={s.name}><Out url={s.url}>{s.name}</Out> <span className="quiet">checked {time(s.checked_at)}</span></li>
        ))}</ul>
      </section>
    </article>
  );
}
