import { type FormEvent, useEffect, useState } from "react";
import { Link, Route, Routes, useNavigate } from "react-router-dom";
import { ApiError, api, message, type Trip, type TripStatus, type Usage, type User } from "./api";
import { PreferencesPage } from "./PreferencesPage";
import { SharedPage } from "./SharedPage";
import { TripPage } from "./TripPage";

/** A shared plan needs no account, so it is decided before anything asks who is signed in. */
export function App() {
  return (
    <Routes>
      <Route path="/shared/:token" element={<SharedPage />} />
      <Route path="*" element={<Account />} />
    </Routes>
  );
}

function Account() {
  const [user, setUser] = useState<User | null>();
  const [error, setError] = useState("");
  const load = () =>
    api
      .me()
      .then(setUser)
      .catch((e) => (e instanceof ApiError && e.status === 401 ? setUser(null) : setError(message(e))));
  useEffect(() => void load(), []);

  if (error) return <main className="narrow"><p role="alert" className="error">{error}</p></main>;
  if (user === undefined) return <main className="narrow"><p className="quiet">Loading…</p></main>;
  if (user === null) return <Login done={load} />;
  return (
    <>
      <header className="bar">
        <Link to="/" className="brand"><img src="/icon.svg" alt="" width="28" height="28" />Roamly AI</Link>
        <span className="quiet email">{user.email}</span>
        <Link to="/preferences">Preferences</Link>
        <button className="plain" onClick={() => api.logout().then(() => setUser(null)).catch((e) => setError(message(e)))}>
          Sign out
        </button>
      </header>
      <Routes>
        <Route path="/" element={<Home />} />
        <Route path="/preferences" element={<PreferencesPage />} />
        <Route path="/trips/:id" element={<TripPage />} />
        <Route path="*" element={<main className="narrow"><h1>Page not found</h1><Link to="/">Go to your trips</Link></main>} />
      </Routes>
    </>
  );
}

function Login({ done }: { done: () => void }) {
  const [options, setOptions] = useState<{ google: boolean; dev: boolean }>();
  const [email, setEmail] = useState("");
  const [error, setError] = useState(
    new URLSearchParams(location.search).get("login") === "failed" ? "Sign-in did not work. Please try again." : "",
  );
  useEffect(() => {
    api.loginOptions().then(setOptions).catch((e) => setError(message(e)));
  }, []);
  const submit = (e: FormEvent) => {
    e.preventDefault();
    api.devLogin(email).then(done).catch((err) => setError(message(err)));
  };
  return (
    <main className="login">
      <img src="/icon.svg" alt="" width="56" height="56" />
      <h1>Roamly AI</h1>
      <p>Describe a trip in your own words and get a day-by-day plan.</p>
      {options?.google && <a className="button" href="/api/auth/google">Continue with Google</a>}
      {options?.dev && (
        <form onSubmit={submit}>
          <label htmlFor="email">Email (local testing only)</label>
          <input id="email" type="email" required value={email} onChange={(e) => setEmail(e.target.value)} />
          <button type="submit">Sign in</button>
        </form>
      )}
      {error && <p role="alert" className="error">{error}</p>}
    </main>
  );
}

const STATUS: Record<TripStatus, string> = {
  planning: "Planning",
  needs_input: "Needs an answer",
  draft: "Plan ready",
  approved: "Approved",
  refused: "Not a trip",
  failed: "Failed",
  cancelled: "Cancelled",
};

function Home() {
  const [trips, setTrips] = useState<Trip[]>();
  const [usage, setUsage] = useState<Usage>();
  const [text, setText] = useState("");
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");
  const go = useNavigate();
  useEffect(() => {
    api.trips().then(setTrips).catch((e) => setError(message(e)));
    api.usage().then(setUsage).catch(() => {}); // only a hint, so the page works without it
  }, []);
  const submit = async (e: FormEvent) => {
    e.preventDefault();
    setBusy(true);
    setError("");
    try {
      go(`/trips/${(await api.createTrip(text)).trip_id}`);
    } catch (err) {
      setError(message(err));
      setBusy(false);
    }
  };
  return (
    <main className="narrow">
      <form className="ask" onSubmit={submit}>
        <h1><label htmlFor="request">Where to next?</label></h1>
        <textarea
          id="request"
          rows={4}
          maxLength={2000}
          required
          value={text}
          onChange={(e) => setText(e.target.value)}
          placeholder="5 days in Tokyo from Dhaka, starting 2027-04-10, for two people who love food and gardens"
        />
        <div className="row">
          <p className="quiet">Say where, when, how long and where you start.</p>
          <button type="submit" disabled={busy || !text.trim()}>{busy ? "Starting…" : "Plan my trip"}</button>
        </div>
        {error && <p role="alert" className="error">{error}</p>}
      </form>
      {usage && (
        <p className={usage.limited ? "warn" : "quiet"}>
          {usage.limited
            ? "You have reached your planning limit. It frees up over the next 24 hours."
            : `${usage.plans} of ${usage.plans_limit} plans and changes used in the last 24 hours.`}
        </p>
      )}
      <h2>Your trips</h2>
      {trips?.length === 0 && <p className="quiet">Plans you make are saved here.</p>}
      <ul className="trips">
        {trips?.map((t) => (
          <li key={t.id}>
            <Link to={`/trips/${t.id}`}>
              <strong>{t.title}</strong>
              <span className={`status ${t.status}`}>{STATUS[t.status]}</span>
              <time className="quiet" dateTime={t.created_at}>{new Date(t.created_at).toLocaleDateString()}</time>
            </Link>
          </li>
        ))}
      </ul>
    </main>
  );
}
