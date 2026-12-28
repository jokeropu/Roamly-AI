import { useEffect, useState } from "react";
import { Link, useParams } from "react-router-dom";
import { ApiError, api, message, type Plan } from "./api";
import { Facts, PlanView } from "./PlanView";
import { Alert, Mark, Scene, Spinner, useTitle } from "./ui";

export function SharedPage() {
  const { token = "" } = useParams();
  const [plan, setPlan] = useState<Plan>();
  const [error, setError] = useState("");
  useEffect(() => {
    api.shared(token).then(setPlan).catch((e) =>
      setError(e instanceof ApiError && e.status === 404 ? "This link does not work any more. Ask the person who sent it for a new one." : message(e)));
  }, [token]);
  useTitle(plan?.title ?? "Shared plan");
  if (!plan) return <main className="narrow center">{error ? <Alert>{error}</Alert> : <Spinner label="Opening the plan…" />}</main>;
  return (
    <main className="trip">
      <header className="trip-head">
        <Scene seed={token} />
        <div>
          <Link to="/" className="back no-print"><Mark size={22} />Roamly AI</Link>
          <h1>{plan.title}</h1>
          <Facts plan={plan} />
        </div>
      </header>
      <p className="quiet">Somebody shared this plan with you. You can read it but not change it.</p>
      <PlanView plan={plan} />
    </main>
  );
}
