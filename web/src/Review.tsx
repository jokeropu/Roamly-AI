import { type FormEvent, useState } from "react";
import { api, message, type PlanVersion, type Trip, type VersionInfo } from "./api";
import { Alert } from "./ui";

const IDEAS = ["Make it cheaper", "A slower pace", "A better hotel", "Check the prices again"];
const DAY = 86_400_000;

export function Versions({ trip, versions, shown, onShow }: {
  trip: Trip;
  versions: VersionInfo[];
  shown: PlanVersion;
  onShow: (planId: string) => void;
}) {
  const approved = trip.approved_version;
  return (
    <div className="versions no-print">
      {versions.length > 1 && (
        <label>
          Version{" "}
          <select value={shown.id} onChange={(e) => onShow(e.target.value)}>
            {versions.map((v) => (
              <option key={v.id} value={v.id}>
                {v.version}
                {v.version === approved ? " (approved)" : ""}: {short(v.change ?? "First plan")}
              </option>
            ))}
          </select>
        </label>
      )}
      <span className={`status ${shown.version === approved ? "approved" : ""}`}>
        {shown.version === approved ? "You approved this version" : "Not approved yet"}
      </span>
      <a href="#decide">{shown.version === approved ? "Ask for a change" : "Approve or ask for a change"}</a>
    </div>
  );
}

const short = (s: string) => (s.length > 50 ? `${s.slice(0, 49)}…` : s);

export function Decide({ trip, plan, done }: { trip: Trip; plan: PlanVersion; done: () => void }) {
  const [change, setChange] = useState("");
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");
  const approved = trip.status === "approved" && trip.approved_version === plan.version;
  const send = (p: Promise<unknown>) => {
    setBusy(true);
    setError("");
    p.then(done)
      .catch((e) => setError(message(e)))
      .finally(() => setBusy(false));
  };
  const submit = (e: FormEvent) => {
    e.preventDefault();
    send(api.revise(plan.id, change));
  };
  const checked = [plan.plan.flight, plan.plan.hotel].flatMap((o) => (o ? [Date.parse(o.checked_at)] : []));
  const days = checked.length ? Math.floor((Date.now() - Math.min(...checked)) / DAY) : 0;
  return (
    <section id="decide" className="decide panel">
      <h2>{approved ? "You approved this plan" : "Happy with this plan?"}</h2>
      {days > 0 && (
        <p className="warn">These prices are {days} {days === 1 ? "day" : "days"} old. Ask Roamly to check them again before you rely on them.</p>
      )}
      {!approved && (
        <>
          <p>Approving marks version {plan.version} as your final plan. Nothing is booked.</p>
          <button disabled={busy} onClick={() => send(api.approve(plan.id))}>Approve this plan</button>
        </>
      )}
      <form className="stack" onSubmit={submit}>
        <label htmlFor="change"><strong>{approved ? "Still want to change something?" : "Or ask for a change"}</strong></label>
        <div className="ideas">
          {IDEAS.map((idea) => <button key={idea} type="button" className="idea" onClick={() => setChange(idea)}>{idea}</button>)}
        </div>
        <textarea id="change" rows={3} maxLength={1000} required value={change} onChange={(e) => setChange(e.target.value)}
          placeholder="For example: make it 4 days, with more museums" />
        <button type="submit" className="secondary" disabled={busy || !change.trim()}>Change the plan</button>
      </form>
      <p className="quiet">You get a new version. This one is kept.</p>
      <Alert>{error}</Alert>
    </section>
  );
}
