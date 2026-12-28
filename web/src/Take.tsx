import { useState } from "react";
import { CalendarPlus, Link2, Printer } from "lucide-react";
import { api, message, type PlanVersion, type Share, type Trip } from "./api";
import { Alert } from "./ui";

/** Ways to take a plan out of Roamly: calendar, paper or PDF, and a link for other people. */
export function Take({ trip, plan, share, changed }: { trip: Trip; plan: PlanVersion; share: Share | null; changed: () => void }) {
  const [note, setNote] = useState("");
  const [error, setError] = useState("");
  const link = share && `${location.origin}/shared/${share.token}`;
  const act = (p: Promise<unknown>) => {
    setNote("");
    setError("");
    p.then(changed).catch((e) => setError(message(e)));
  };
  const copy = () =>
    navigator.clipboard.writeText(link ?? "").then(() => setNote("Copied."), () => setNote("Select the link and copy it."));
  const print = () => {
    // Browsers suggest the page title as the file name.
    const before = document.title;
    document.title = `${trip.title} (Roamly)`;
    window.print();
    document.title = before;
  };
  return (
    <section className="take panel">
      <h2>Take it with you</h2>
      <div className="take-ways">
        <a className="button secondary" href={`/api/plans/${plan.id}/calendar.ics`} download><CalendarPlus aria-hidden />Add to calendar</a>
        <button className="secondary" onClick={print}><Printer aria-hidden />Print or save as PDF</button>
        {!share && <button className="secondary" onClick={() => act(api.sharePlan(plan.id))}><Link2 aria-hidden />Create a share link</button>}
      </div>
      {link && (
        <>
          <label htmlFor="share">Anyone with this link can read version {share.version}</label>
          <input id="share" readOnly value={link} onFocus={(e) => e.target.select()} />
          <div className="actions start">
            <button className="plain" onClick={copy}>Copy the link</button>
            {share.version !== plan.version && (
              <button className="plain" onClick={() => act(api.sharePlan(plan.id))}>Show version {plan.version} instead</button>
            )}
            <button className="plain" onClick={() => act(api.stopSharing(trip.id))}>Stop sharing</button>
          </div>
        </>
      )}
      <p className="quiet">
        A shared plan shows the flights, hotel, prices and daily plan. Your request, budget and email are left out.
      </p>
      <p role="status">{note}</p>
      <Alert>{error}</Alert>
    </section>
  );
}
