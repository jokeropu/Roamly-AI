import type { Flight, Plan, Weather } from "./api";

const day = (iso: string) =>
  new Date(`${iso}T00:00:00Z`).toLocaleDateString(undefined, { weekday: "short", day: "numeric", month: "short", timeZone: "UTC" });
const time = (iso: string) => new Date(iso).toLocaleString(undefined, { dateStyle: "medium", timeStyle: "short" });
const money = (n: number, currency: string) => {
  try {
    return new Intl.NumberFormat(undefined, { style: "currency", currency, maximumFractionDigits: 0 }).format(n);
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
  if (w.kind === "last_year") return `Last year: ${range}${w.rain_mm ? `, ${Math.round(w.rain_mm)} mm rain` : ""}`;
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

export function PlanView({ plan }: { plan: Plan }) {
  return (
    <article>
      {plan.sample && (
        <p className="banner" role="note">This plan uses sample data. Its flights, prices, places and weather are invented.</p>
      )}
      <p className="lead">{plan.summary}</p>
      {plan.notices.length > 0 && <ul className="notices">{plan.notices.map((n) => <li key={n}>{n}</li>)}</ul>}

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

      <section>
        <h2>Day by day</h2>
        <div className="days">
          {plan.days.map((d) => (
            <section key={d.date} className="day">
              <h3>{day(d.date)}<span>{d.title}</span></h3>
              {d.weather && <p className="quiet">{weatherText(d.weather)}</p>}
              <ol>
                {d.items.map((it, i) => (
                  <li key={i} className={it.kind}>
                    <time>{it.start}</time>
                    <div>
                      <strong>{it.title}</strong>
                      {it.place && <span className="quiet">{it.place.address}</span>}
                      {it.note && <span>{it.note}</span>}
                      {!it.checked && <span className="quiet">Suggestion, not looked up</span>}
                    </div>
                  </li>
                ))}
              </ol>
            </section>
          ))}
        </div>
      </section>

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
