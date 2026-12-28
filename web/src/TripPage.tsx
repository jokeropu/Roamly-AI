import { type FormEvent, useCallback, useEffect, useMemo, useRef, useState } from "react";
import { Link, useNavigate, useParams } from "react-router-dom";
import { ArrowLeft, Trash2 } from "lucide-react";
import { api, message, type PlanVersion, type Question, type RunEvent, type TripDetail } from "./api";
import { Decide, Versions } from "./Review";
import { Facts, PlanView } from "./PlanView";
import { Take } from "./Take";
import { Alert, Confirm, Scene, Spinner, useTitle } from "./ui";

export function TripPage() {
  const { id = "" } = useParams();
  return <TripView key={id} id={id} />;
}

function TripView({ id }: { id: string }) {
  const [detail, setDetail] = useState<TripDetail>();
  const [older, setOlder] = useState<PlanVersion>();
  const [error, setError] = useState("");
  const [deleting, setDeleting] = useState(false);
  const go = useNavigate();
  useTitle(detail?.trip.title ?? "Trip");
  const load = useCallback(async () => {
    try {
      const d = await api.trip(id);
      // An approved trip opens on the approved version, even when a newer one exists.
      const approved = d.trip.status === "approved" && d.trip.approved_version !== d.plan?.version
        ? d.versions.find((v) => v.version === d.trip.approved_version)
        : undefined;
      setOlder(approved && (await api.plan(approved.id)));
      setDetail(d);
      setError("");
    } catch (e) {
      setError(message(e));
    }
  }, [id]);
  useEffect(() => void load(), [load]);

  const run = detail?.run;
  const working = run?.status === "queued" || run?.status === "running";
  const events = useRunEvents(run?.id, working, load);
  const act = (p: Promise<unknown>, then: () => void) => p.then(then).catch((e) => setError(message(e)));

  if (!detail) {
    return <main className="narrow center">{error ? <><Alert>{error}</Alert><Link to="/trips">All trips</Link></> : <Spinner label="Opening your trip…" />}</main>;
  }
  const { trip, versions } = detail;
  const plan = older ?? detail.plan;
  const busy = working || run?.status === "waiting";
  const show = (planId: string) =>
    planId === detail.plan?.id ? setOlder(undefined) : act(api.plan(planId).then(setOlder), () => setError(""));
  const changing = busy || run?.status === "failed" || run?.status === "refused" || run?.status === "cancelled" || !!error;
  return (
    <main className="trip">
      <header className="trip-head">
        <Scene seed={trip.id} />
        <div>
          <Link to="/trips" className="back no-print"><ArrowLeft aria-hidden />All trips</Link>
          <h1>{trip.title}</h1>
          {plan && <Facts plan={plan.plan} />}
        </div>
      </header>
      {plan && <Versions trip={trip} versions={versions} shown={plan} onShow={show} />}
      {changing && (
        <section className="now no-print">
          {(!plan || busy) && <blockquote>{run?.change ?? trip.request_text}</blockquote>}
          <Alert>{error}</Alert>
          {working && <Progress events={events} />}
          {run?.status === "waiting" && run.question && <Ask key={run.question.id} tripId={id} question={run.question} done={load} />}
          {busy && (
            <button className="secondary" onClick={() => act(api.cancel(run.id), load)}>{run.change ? "Stop this change" : "Stop planning"}</button>
          )}
          {(run?.status === "failed" || run?.status === "refused") && (
            <p role="alert" className="error">{run.change && `Your change “${run.change}” was not made. `}{run.error}</p>
          )}
          {run?.status === "cancelled" && (
            <p className="quiet">{run.change ? "You stopped the last change, so the plan is as it was." : "You stopped this plan."}</p>
          )}
          {!plan && !busy && <Link className="button" to="/">Plan another trip</Link>}
        </section>
      )}
      {plan ? (
        <div className="trip-body">
          <PlanView plan={plan.plan} />
          <aside>
            {!busy && <Decide key={plan.id} trip={trip} plan={plan} done={load} />}
            <Take key={`take-${plan.id}`} trip={trip} plan={plan} share={detail.share} changed={load} />
            {!working && <DeleteButton onClick={() => setDeleting(true)} />}
          </aside>
        </div>
      ) : !working && <DeleteButton onClick={() => setDeleting(true)} />}
      {deleting && (
        <Confirm title="Delete this trip?" action="Delete trip" onClose={() => setDeleting(false)}
          onYes={() => act(api.deleteTrip(id).finally(() => setDeleting(false)), () => go("/trips"))}>
          <p>Every version of the plan goes with it, and a share link stops working. This cannot be undone.</p>
        </Confirm>
      )}
    </main>
  );
}

function DeleteButton({ onClick }: { onClick: () => void }) {
  return <button className="plain danger no-print" onClick={onClick}><Trash2 aria-hidden />Delete trip</button>;
}

/** Follows a run. The server replays saved events first, so a reload loses nothing. */
function useRunEvents(runId: string | undefined, active: boolean, ended: () => void) {
  const [events, setEvents] = useState<RunEvent[]>([]);
  const onEnd = useRef(ended);
  onEnd.current = ended;
  useEffect(() => {
    if (!runId || !active) return;
    setEvents([]);
    const source = new EventSource(`/api/runs/${runId}/events`);
    source.onmessage = (m) => {
      const e = JSON.parse(m.data) as RunEvent;
      setEvents((old) => (e.seq > (old.at(-1)?.seq ?? 0) ? [...old, e] : old));
    };
    source.addEventListener("end", () => {
      source.close();
      onEnd.current();
    });
    source.onerror = () => {
      // The browser reconnects by itself unless the server refused the request.
      if (source.readyState === EventSource.CLOSED) onEnd.current();
    };
    return () => source.close();
  }, [runId, active]);
  return events;
}

type Step = { label: string; summary: string; reason?: string; state: "running" | "done" | "problem" };

function Progress({ events }: { events: RunEvent[] }) {
  const steps = useMemo(() => {
    const map = new Map<string, Step>();
    for (const { type, data } of events) {
      if (!data.agent) continue;
      const summary = data.summary ?? "";
      if (type === "agent.finished") {
        map.set(data.agent, { label: data.label ?? "", summary, reason: data.reason, state: data.ok === false ? "problem" : "done" });
      } else {
        map.set(data.agent, { label: data.label ?? "", summary, state: "running" });
      }
    }
    return [...map];
  }, [events]);
  const retrying = events.at(-1)?.type === "run.retrying";
  return (
    <section aria-label="Progress" aria-live="polite">
      <ol className="steps">
        {steps.length === 0 && <li className="running"><span>Waiting to start</span></li>}
        {steps.map(([agent, s]) => (
          <li key={agent} className={s.state}>
            <span>{s.label}</span>
            <span className="quiet">{s.summary || (s.state === "running" ? "Working…" : "")}</span>
            {s.reason && <span className="quiet reason">{s.reason}</span>}
          </li>
        ))}
      </ol>
      {retrying && <p className="quiet">Something went wrong. Trying again from the last finished step.</p>}
      <p className="quiet">You can close this page. Planning goes on, and the trip waits for you under Trips.</p>
    </section>
  );
}

function Ask({ tripId, question, done }: { tripId: string; question: Question; done: () => void }) {
  const [answer, setAnswer] = useState("");
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");
  const submit = (e: FormEvent) => {
    e.preventDefault();
    setBusy(true);
    api.answer(tripId, question.id, answer).then(done).catch((err) => {
      setError(message(err));
      setBusy(false);
    });
  };
  return (
    <form className="ask stack" onSubmit={submit}>
      <label htmlFor="answer"><strong>{question.text}</strong></label>
      <input id="answer" required maxLength={500} autoFocus value={answer} onChange={(e) => setAnswer(e.target.value)}
        placeholder="For example: 2027-04-10, 5 days, from Dhaka" />
      <button type="submit" disabled={busy || !answer.trim()}>Continue</button>
      <Alert>{error}</Alert>
    </form>
  );
}
