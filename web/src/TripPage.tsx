import { type FormEvent, useCallback, useEffect, useMemo, useRef, useState } from "react";
import { Link, useNavigate, useParams } from "react-router-dom";
import { api, message, type PlanVersion, type Question, type RunEvent, type TripDetail } from "./api";
import { Decide, Versions } from "./Review";
import { PlanView } from "./PlanView";
import { Take } from "./Take";

export function TripPage() {
  const { id = "" } = useParams();
  return <TripView key={id} id={id} />;
}

function TripView({ id }: { id: string }) {
  const [detail, setDetail] = useState<TripDetail>();
  const [older, setOlder] = useState<PlanVersion>();
  const [error, setError] = useState("");
  const go = useNavigate();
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
    return <main className="narrow">{error ? <p role="alert" className="error">{error}</p> : <p className="quiet">Loading…</p>}</main>;
  }
  const { trip, versions } = detail;
  const plan = older ?? detail.plan;
  const busy = working || run?.status === "waiting";
  const show = (planId: string) =>
    planId === detail.plan?.id ? setOlder(undefined) : act(api.plan(planId).then(setOlder), () => setError(""));
  return (
    <main className={plan ? "wide" : "narrow"}>
      <p className="no-print"><Link to="/">All trips</Link></p>
      <h1>{trip.title}</h1>
      {plan && <Versions trip={trip} versions={versions} shown={plan} onShow={show} />}
      {(!plan || busy) && <blockquote>{run?.change ?? trip.request_text}</blockquote>}
      {error && <p role="alert" className="error">{error}</p>}
      {working && <Progress events={events} />}
      {run?.status === "waiting" && run.question && <Ask key={run.question.id} tripId={id} question={run.question} done={load} />}
      {busy && (
        <button className="plain" onClick={() => act(api.cancel(run.id), load)}>{run.change ? "Stop this change" : "Stop planning"}</button>
      )}
      {(run?.status === "failed" || run?.status === "refused") && (
        <p role="alert" className="error">{run.change && `Your change “${run.change}” was not made. `}{run.error}</p>
      )}
      {run?.status === "cancelled" && (
        <p className="quiet">{run.change ? "You stopped the last change, so the plan is as it was." : "You stopped this plan."}</p>
      )}
      {plan && <PlanView plan={plan.plan} />}
      {plan && <Take key={`take-${plan.id}`} trip={trip} plan={plan} share={detail.share} changed={load} />}
      {plan && !busy && <Decide key={plan.id} trip={trip} plan={plan} done={load} />}
      {!working && (
        <button
          className="plain danger"
          onClick={() => window.confirm("Delete this trip and its plan?") && act(api.deleteTrip(id), () => go("/"))}
        >
          Delete trip
        </button>
      )}
    </main>
  );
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

type Step = { label: string; summary: string; state: "running" | "done" | "problem" };

function Progress({ events }: { events: RunEvent[] }) {
  const steps = useMemo(() => {
    const map = new Map<string, Step>();
    for (const { type, data } of events) {
      if (!data.agent) continue;
      const summary = data.summary ?? "";
      if (type === "agent.finished") {
        map.set(data.agent, { label: data.label ?? "", summary, state: data.ok === false ? "problem" : "done" });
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
        {steps.length === 0 && <li className="running">Waiting to start</li>}
        {steps.map(([agent, s]) => (
          <li key={agent} className={s.state}>
            <span>{s.label}</span>
            <span className="quiet">{s.summary || (s.state === "running" ? "Working…" : "")}</span>
          </li>
        ))}
      </ol>
      {retrying && <p className="quiet">Something went wrong. Trying again from the last finished step.</p>}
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
    <form className="ask" onSubmit={submit}>
      <label htmlFor="answer"><strong>{question.text}</strong></label>
      <input id="answer" required maxLength={500} autoFocus value={answer} onChange={(e) => setAnswer(e.target.value)}
        placeholder="For example: 2027-04-10, 5 days, from Dhaka" />
      <button type="submit" disabled={busy || !answer.trim()}>Continue</button>
      {error && <p role="alert" className="error">{error}</p>}
    </form>
  );
}
