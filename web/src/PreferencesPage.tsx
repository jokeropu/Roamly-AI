import { type FormEvent, useEffect, useState } from "react";
import { Link } from "react-router-dom";
import { api, message, type Preferences } from "./api";

const EMPTY: Preferences = { home_city: "", diet: "", pace: "", budget_style: "", needs: "" };

export function PreferencesPage() {
  const [p, setP] = useState<Preferences>();
  const [note, setNote] = useState("");
  const [error, setError] = useState("");
  useEffect(() => {
    api.preferences().then(setP).catch((e) => setError(message(e)));
  }, []);
  const set = (field: keyof Preferences) => (e: { target: { value: string } }) => {
    setNote("");
    setP((old) => old && { ...old, [field]: e.target.value });
  };
  const run = (work: Promise<Preferences>, done: string) => {
    setError("");
    work.then((saved) => { setP(saved); setNote(done); }).catch((e) => setError(message(e)));
  };
  return (
    <main className="narrow">
      <p><Link to="/">All trips</Link></p>
      <h1>Preferences</h1>
      <p>Roamly uses these for new plans. What you write in a request wins over them.</p>
      {p && (
        <form className="prefs" onSubmit={(e: FormEvent) => { e.preventDefault(); run(api.savePreferences(p), "Saved."); }}>
          <label>Home city
            <input maxLength={100} value={p.home_city} onChange={set("home_city")} placeholder="Dhaka" />
          </label>
          <label>Diet
            <input maxLength={200} value={p.diet} onChange={set("diet")} placeholder="Vegetarian" />
          </label>
          <label>Pace
            <select value={p.pace} onChange={set("pace")}>
              <option value="">No preference</option>
              <option value="slow">Slow</option>
              <option value="medium">Medium</option>
              <option value="fast">Fast</option>
            </select>
          </label>
          <label>Spending
            <select value={p.budget_style} onChange={set("budget_style")}>
              <option value="">No preference</option>
              <option value="low">Low-cost</option>
              <option value="medium">Mid-range</option>
              <option value="high">High-end</option>
            </select>
          </label>
          <label>Other needs
            <input maxLength={300} value={p.needs} onChange={set("needs")} placeholder="Step-free access" />
          </label>
          <div className="row">
            <button type="submit">Save</button>
            <button type="button" className="plain" onClick={() => run(api.deletePreferences().then(() => EMPTY), "Deleted.")}>
              Delete my preferences
            </button>
          </div>
        </form>
      )}
      <p role="status">{note}</p>
      {error && <p role="alert" className="error">{error}</p>}
    </main>
  );
}
