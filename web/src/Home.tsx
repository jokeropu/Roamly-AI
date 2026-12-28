import { useEffect, useState } from "react";
import { Link, useNavigate } from "react-router-dom";
import { Compass, Search } from "lucide-react";
import { api, message, type Trip, type TripStatus, type Usage } from "./api";
import { Composer } from "./Composer";
import { draft, useUser } from "./session";
import { Alert, Scene, useTitle } from "./ui";

const STATUS: Record<TripStatus, string> = {
  planning: "Planning",
  needs_input: "Needs an answer",
  draft: "Plan ready",
  approved: "Approved",
  refused: "Not a trip",
  failed: "Failed",
  cancelled: "Cancelled",
};
const IDEAS = [
  "4 days in Istanbul for two, history and vegetarian food",
  "A slow week in Goa with beaches and seafood",
  "5 days in Singapore with two kids",
  "A long weekend in Rome on a small budget",
];

export function Home() {
  useTitle("New trip");
  const user = useUser();
  const [trips, setTrips] = useState<Trip[]>();
  const [usage, setUsage] = useState<Usage>();
  const [start, setStart] = useState(() => ({ text: draft.get(), n: 0 }));
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");
  const go = useNavigate();
  useEffect(() => {
    api.trips().then(setTrips).catch((e) => setError(message(e)));
    api.usage().then(setUsage).catch(() => {}); // only a hint, so the page works without it
  }, []);
  const plan = async (request: string) => {
    setBusy(true);
    setError("");
    try {
      const { trip_id } = await api.createTrip(request);
      draft.clear();
      go(`/trips/${trip_id}`);
    } catch (err) {
      setError(message(err));
      setBusy(false);
    }
  };
  const first = user.name.split(" ")[0];
  return (
    <main className="home">
      <section className="planner">
        <Scene seed={user.id} />
        <div>
          {first && <p className="hello">Hello, {first}</p>}
          <h1><label htmlFor="request">Where to next?</label></h1>
          <Composer key={start.n} initial={start.text} busy={busy} onPlan={plan} />
          <Alert>{error}</Alert>
        </div>
      </section>
      <div className="ideas" aria-label="Ideas" role="group">
        {IDEAS.map((idea) => <button key={idea} className="idea" onClick={() => setStart({ text: idea, n: start.n + 1 })}>{idea}</button>)}
      </div>
      {usage && (
        <p className={usage.limited ? "warn" : "quiet"}>
          {usage.limited
            ? "You have reached your planning limit. It frees up over the next 24 hours."
            : `${usage.plans} of ${usage.plans_limit} plans and changes used in the last 24 hours.`}
        </p>
      )}
      <div className="section-head">
        <h2>Your trips</h2>
        {!!trips && trips.length > 6 && <Link to="/trips">See all {trips.length}</Link>}
      </div>
      <Cards trips={trips?.slice(0, 6)} />
    </main>
  );
}

function Cards({ trips }: { trips: Trip[] | undefined }) {
  if (!trips) return <ul className="cards" aria-busy="true">{[1, 2, 3].map((n) => <li key={n} className="skeleton" />)}</ul>;
  if (trips.length === 0) {
    return <div className="empty"><Compass aria-hidden /><p>Plans you make are saved here. Describe a trip above to make the first one.</p></div>;
  }
  return (
    <ul className="cards">
      {trips.map((t) => (
        <li key={t.id}>
          <Link to={`/trips/${t.id}`} className="card">
            <Scene seed={t.id} />
            <span className="card-text">
              <strong>{t.title}</strong>
              <span className="card-foot">
                <span className={`status ${t.status}`}>{STATUS[t.status]}</span>
                <time className="quiet" dateTime={t.created_at}>{new Date(t.created_at).toLocaleDateString(undefined, { day: "numeric", month: "short" })}</time>
              </span>
            </span>
          </Link>
        </li>
      ))}
    </ul>
  );
}

const FILTERS: { label: string; has: TripStatus[] }[] = [
  { label: "All", has: [] },
  { label: "In progress", has: ["planning", "needs_input"] },
  { label: "Plan ready", has: ["draft"] },
  { label: "Approved", has: ["approved"] },
  { label: "Did not finish", has: ["failed", "refused", "cancelled"] },
];

export function TripsPage() {
  useTitle("Your trips");
  const [trips, setTrips] = useState<Trip[]>();
  const [error, setError] = useState("");
  const [find, setFind] = useState("");
  const [filter, setFilter] = useState(0);
  useEffect(() => {
    api.trips().then(setTrips).catch((e) => setError(message(e)));
  }, []);
  const has = FILTERS[filter]!.has;
  const words = find.trim().toLowerCase();
  const shown = trips?.filter((t) => (!has.length || has.includes(t.status)) && `${t.title} ${t.request_text}`.toLowerCase().includes(words));
  return (
    <main className="home">
      <h1>Your trips</h1>
      {!!trips?.length && (
        <div className="filters">
          <label className="search"><Search aria-hidden /><span className="hidden-label">Search your trips</span>
            <input type="search" value={find} onChange={(e) => setFind(e.target.value)} placeholder="Search your trips" />
          </label>
          <div className="ideas" role="group" aria-label="Show">
            {FILTERS.map((f, i) => <button key={f.label} className="idea" aria-pressed={i === filter} onClick={() => setFilter(i)}>{f.label}</button>)}
          </div>
        </div>
      )}
      <Alert>{error}</Alert>
      {trips?.length && shown?.length === 0 ? <p className="quiet">No trip matches.</p> : !error && <Cards trips={shown} />}
    </main>
  );
}
