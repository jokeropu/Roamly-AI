import { useEffect, useState } from "react";
import { Link, useParams } from "react-router-dom";
import { ApiError, api, message, type Plan } from "./api";
import { PlanView } from "./PlanView";

export function SharedPage() {
  const { token = "" } = useParams();
  const [plan, setPlan] = useState<Plan>();
  const [error, setError] = useState("");
  useEffect(() => {
    api.shared(token).then(setPlan).catch((e) =>
      setError(e instanceof ApiError && e.status === 404 ? "This link does not work any more. Ask the person who sent it for a new one." : message(e)));
  }, [token]);
  if (!plan) return <main className="narrow">{error ? <p role="alert" className="error">{error}</p> : <p className="quiet">Loading…</p>}</main>;
  return (
    <main className="wide">
      <h1>{plan.title}</h1>
      <p className="quiet">A plan shared with you from <Link to="/">Roamly AI</Link>. You can read it but not change it.</p>
      <PlanView plan={plan} />
    </main>
  );
}
