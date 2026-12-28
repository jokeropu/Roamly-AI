import { type FormEvent, type ReactNode, useEffect, useRef, useState } from "react";
import { Link, Navigate, useLocation, useNavigate } from "react-router-dom";
import { MailCheck } from "lucide-react";
import { api, message } from "./api";
import { nextPage, useSession } from "./session";
import { Alert, Field, Mark, PasswordField, Scene, Spinner, useTitle } from "./ui";

function Frame({ title, children }: { title: string; children: ReactNode }) {
  useTitle(title);
  return (
    <main className="auth">
      <section className="auth-form">
        <Link to="/" className="brand"><Mark />Roamly AI</Link>
        <div>
          <h1>{title}</h1>
          {children}
        </div>
      </section>
      <div className="auth-art"><Scene seed="roamly" scene={3} /></div>
    </main>
  );
}

/** Runs a request once at a time and keeps its error. */
function useSubmit() {
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");
  const submit = (work: () => Promise<unknown>) => (e: FormEvent) => {
    e.preventDefault();
    if (busy) return;
    setBusy(true);
    setError("");
    work().catch((err) => setError(message(err))).finally(() => setBusy(false));
  };
  return { busy, error, submit };
}

function Google({ children }: { children: string }) {
  const { options } = useSession();
  if (!options.google) return null;
  return (
    <>
      <a className="button secondary google" href="/api/auth/google">
        <svg viewBox="0 0 24 24" aria-hidden="true">
          <path fill="#4285f4" d="M23.5 12.3c0-.8-.1-1.6-.2-2.3H12v4.4h6.5a5.5 5.5 0 0 1-2.4 3.6v3h3.9c2.2-2.1 3.5-5.1 3.5-8.7z" />
          <path fill="#34a853" d="M12 24c3.2 0 6-1.1 8-2.9l-3.9-3c-1.1.7-2.5 1.2-4.1 1.2-3.1 0-5.8-2.1-6.7-5H1.2v3.1A12 12 0 0 0 12 24z" />
          <path fill="#fbbc05" d="M5.3 14.3a7.2 7.2 0 0 1 0-4.6V6.6H1.2a12 12 0 0 0 0 10.8z" />
          <path fill="#ea4335" d="M12 4.7c1.8 0 3.3.6 4.6 1.8L20 3a12 12 0 0 0-18.8 3.6l4.1 3.1c.9-2.9 3.6-5 6.7-5z" />
        </svg>
        {children}
      </a>
      <p className="or"><span>or use your email</span></p>
    </>
  );
}

export function LoginPage() {
  const { user, options, setUser, reload } = useSession();
  const [email, setEmail] = useState("");
  const [password, setPassword] = useState("");
  const [devEmail, setDevEmail] = useState("");
  const { busy, error, submit } = useSubmit();
  const failed = new URLSearchParams(useLocation().search).get("failed") === "google";
  if (user) return <Navigate to={nextPage.get() || "/"} replace />;
  return (
    <Frame title="Log in">
      <Google>Continue with Google</Google>
      <form className="stack" onSubmit={submit(() => api.login(email, password).then(setUser))}>
        <Field label="Email"><input type="email" required autoComplete="email" value={email} onChange={(e) => setEmail(e.target.value)} /></Field>
        <PasswordField label="Password" value={password} onChange={setPassword} />
        <Link to="/forgot" className="small">Forgot your password?</Link>
        <Alert>{error || (failed && "Google sign-in did not work. Please try again.")}</Alert>
        <button type="submit" disabled={busy}>Log in</button>
      </form>
      <p>New here? <Link to="/signup">Create an account</Link></p>
      {options.dev && (
        <form className="stack local" onSubmit={submit(() => api.devLogin(devEmail).then(reload))}>
          <Field label="Email (local testing only)">
            <input type="email" required value={devEmail} onChange={(e) => setDevEmail(e.target.value)} />
          </Field>
          <button type="submit" className="secondary" disabled={busy}>Sign in without a password</button>
        </form>
      )}
    </Frame>
  );
}

export function SignUpPage() {
  const { user, setUser } = useSession();
  const [name, setName] = useState("");
  const [email, setEmail] = useState("");
  const [password, setPassword] = useState("");
  const { busy, error, submit } = useSubmit();
  if (user) return <Navigate to={nextPage.get() || "/"} replace />;
  return (
    <Frame title="Create your account">
      <Google>Sign up with Google</Google>
      <form className="stack" onSubmit={submit(() => api.signUp(name, email, password).then(setUser))}>
        <Field label="Name"><input required maxLength={80} autoComplete="name" value={name} onChange={(e) => setName(e.target.value)} /></Field>
        <Field label="Email"><input type="email" required maxLength={200} autoComplete="email" value={email} onChange={(e) => setEmail(e.target.value)} /></Field>
        <PasswordField label="Password" isNew value={password} onChange={setPassword} />
        <Alert>{error}</Alert>
        <button type="submit" disabled={busy}>Create account</button>
      </form>
      <p className="small quiet">Read <Link to="/privacy">what Roamly saves and who sees it</Link>.</p>
      <p>Have an account? <Link to="/login">Log in</Link></p>
    </Frame>
  );
}

export function ForgotPage() {
  const { options } = useSession();
  const [email, setEmail] = useState("");
  const [sent, setSent] = useState(false);
  const { busy, error, submit } = useSubmit();
  if (sent) {
    return (
      <Frame title="Check your email">
        <p>If <strong>{email}</strong> has a Roamly account, a link to choose a new password is on its way. It works for one hour.</p>
        <p className="quiet">Nothing there after a few minutes? Look in your spam folder.</p>
        {options.dev && <DevMail email={email} />}
        <p><Link to="/login">Back to log in</Link></p>
      </Frame>
    );
  }
  return (
    <Frame title="Forgot your password?">
      {options.email ? (
        <form className="stack" onSubmit={submit(() => api.forgot(email).then(() => setSent(true)))}>
          <p>Enter your email and Roamly sends you a link to choose a new one.</p>
          <Field label="Email"><input type="email" required autoComplete="email" value={email} onChange={(e) => setEmail(e.target.value)} /></Field>
          <Alert>{error}</Alert>
          <button type="submit" disabled={busy}>Send the link</button>
        </form>
      ) : (
        <p>Roamly cannot send emails yet. If your address is a Google account, continue with Google and set a new password in Settings.</p>
      )}
      <p><Link to="/login">Back to log in</Link></p>
    </Frame>
  );
}

/** Local copies keep their emails in memory instead of sending them. */
export function DevMail({ email }: { email: string }) {
  return <p className="small"><a href={`/api/dev/mail?to=${encodeURIComponent(email)}`} target="_blank" rel="noreferrer">Local testing: open the emails for this address</a></p>;
}

export function ResetPage() {
  const { setUser } = useSession();
  const token = useLocation().hash.slice(1);
  const [password, setPassword] = useState("");
  const { busy, error, submit } = useSubmit();
  const go = useNavigate();
  return (
    <Frame title="Choose a new password">
      {token ? (
        <form className="stack" onSubmit={submit(() => api.reset(token, password).then((u) => { setUser(u); go("/", { replace: true }); }))}>
          <p>You are then logged out everywhere else.</p>
          <PasswordField label="New password" isNew value={password} onChange={setPassword} />
          <Alert>{error}</Alert>
          <button type="submit" disabled={busy}>Save and log in</button>
        </form>
      ) : <p>This link is not complete. Open it again from the email.</p>}
      <p><Link to="/forgot">Send a new link</Link></p>
    </Frame>
  );
}

/** Opened from the email. Only the person who is logged in to that account can confirm it. */
export function ConfirmPage() {
  const { user, reload } = useSession();
  const { hash } = useLocation();
  const [state, setState] = useState<"working" | "done" | "failed">("working");
  const [error, setError] = useState("");
  const started = useRef(false);
  useEffect(() => {
    if (!user || started.current) return;
    started.current = true;
    api.confirm(hash.slice(1)).then(reload).then(() => setState("done")).catch((e) => {
      setError(message(e));
      setState("failed");
    });
  }, [user, hash, reload]);
  useTitle("Confirm your email");
  if (!user) {
    nextPage.set(`/confirm${hash}`);
    return <Navigate to="/login" replace />;
  }
  return (
    <main className="narrow center">
      {state === "working" && <Spinner label="Confirming your email…" />}
      {state === "done" && (
        <>
          <MailCheck className="big-icon" aria-hidden />
          <h1>Your email is confirmed</h1>
          <p>You can now plan more trips each day, and reset your password if you forget it.</p>
          <Link className="button" to="/">Plan a trip</Link>
        </>
      )}
      {state === "failed" && <><h1>That did not work</h1><Alert>{error}</Alert><Link className="button" to="/settings">Go to Settings</Link></>}
    </main>
  );
}
