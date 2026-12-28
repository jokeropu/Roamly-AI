import { type FormEvent, type ReactNode, useEffect, useState } from "react";
import { BadgeCheck, CircleAlert } from "lucide-react";
import { api, message, type Preferences } from "./api";
import { DevMail } from "./AuthPages";
import { useSession, useUser } from "./session";
import { Alert, Confirm, Field, PasswordField, useTitle } from "./ui";

/** One block of settings, which keeps its own result and error next to its button. */
function useSave() {
  const [state, setState] = useState({ busy: false, note: "", error: "" });
  const run = (work: () => Promise<unknown>, note: string) => {
    setState({ busy: true, note: "", error: "" });
    return work().then(
      () => { setState({ busy: false, note, error: "" }); return true; },
      (e) => { setState({ busy: false, note: "", error: message(e) }); return false; },
    );
  };
  const result = <>{state.note && <p role="status" className="saved">{state.note}</p>}<Alert>{state.error}</Alert></>;
  return { busy: state.busy, run, result };
}

function Block({ title, about, children }: { title: string; about: string; children: ReactNode }) {
  return (
    <section className="setting">
      <div><h2>{title}</h2><p className="quiet">{about}</p></div>
      <div>{children}</div>
    </section>
  );
}

export function SettingsPage() {
  useTitle("Settings");
  return (
    <main className="settings">
      <h1>Settings</h1>
      <Travel />
      <Profile />
      <Password />
      <Devices />
      <Remove />
    </main>
  );
}

const EMPTY: Preferences = { home_city: "", diet: "", pace: "", budget_style: "", needs: "" };

function Travel() {
  const [p, setP] = useState<Preferences>();
  const [error, setError] = useState("");
  const { busy, run, result } = useSave();
  useEffect(() => {
    api.preferences().then(setP).catch((e) => setError(message(e)));
  }, []);
  const set = (field: keyof Preferences) => (e: { target: { value: string } }) => setP((old) => old && { ...old, [field]: e.target.value });
  return (
    <Block title="Travel preferences" about="Used for new plans. What you write in a request wins over them.">
      <Alert>{error}</Alert>
      {p && (
        <form className="stack" onSubmit={(e: FormEvent) => { e.preventDefault(); void run(() => api.savePreferences(p).then(setP), "Saved."); }}>
          <Field label="Home city"><input maxLength={100} value={p.home_city} onChange={set("home_city")} placeholder="Delhi" /></Field>
          <Field label="Diet"><input maxLength={200} value={p.diet} onChange={set("diet")} placeholder="Vegetarian" /></Field>
          <div className="pair">
            <Field label="Pace">
              <select value={p.pace} onChange={set("pace")}>
                <option value="">No preference</option>
                <option value="slow">Slow</option>
                <option value="medium">Medium</option>
                <option value="fast">Fast</option>
              </select>
            </Field>
            <Field label="Spending">
              <select value={p.budget_style} onChange={set("budget_style")}>
                <option value="">No preference</option>
                <option value="low">Low-cost</option>
                <option value="medium">Mid-range</option>
                <option value="high">High-end</option>
              </select>
            </Field>
          </div>
          <Field label="Other needs"><input maxLength={300} value={p.needs} onChange={set("needs")} placeholder="Step-free access" /></Field>
          <div className="actions start">
            <button type="submit" disabled={busy}>Save preferences</button>
            <button type="button" className="plain" disabled={busy} onClick={() => run(() => api.deletePreferences().then(() => setP(EMPTY)), "Deleted.")}>
              Delete my preferences
            </button>
          </div>
          {result}
        </form>
      )}
    </Block>
  );
}

function Profile() {
  const user = useUser();
  const { options, setUser } = useSession();
  const [name, setName] = useState(user.name);
  const { busy, run, result } = useSave();
  const mail = useSave();
  return (
    <Block title="Profile" about="Your name is only shown to you.">
      <form className="stack" onSubmit={(e: FormEvent) => { e.preventDefault(); void run(() => api.rename(name).then(setUser), "Name saved."); }}>
        <Field label="Name"><input required maxLength={80} autoComplete="name" value={name} onChange={(e) => setName(e.target.value)} /></Field>
        <div className="actions start"><button type="submit" disabled={busy || !name.trim() || name === user.name}>Save name</button></div>
        {result}
      </form>
      <p className="email-line">
        {user.confirmed ? <BadgeCheck aria-hidden /> : <CircleAlert aria-hidden className="warn" />}
        <span><strong>{user.email}</strong> {user.confirmed ? "Confirmed" : "Not confirmed"}{user.has_google && ", connected to Google"}</span>
      </p>
      {!user.confirmed && (options.email ? (
        <>
          <button className="secondary" disabled={mail.busy} onClick={() => mail.run(api.sendConfirm, "Sent. Check your spam folder too.")}>Send a confirmation link</button>
          {mail.result}
          {options.dev && <DevMail email={user.email} />}
        </>
      ) : options.google && <p className="quiet">To confirm it, log out and continue with the Google account that has this address.</p>)}
    </Block>
  );
}

function Password() {
  const user = useUser();
  const { reload } = useSession();
  const [current, setCurrent] = useState("");
  const [next, setNext] = useState("");
  const { busy, run, result } = useSave();
  const save = async (e: FormEvent) => {
    e.preventDefault();
    if (await run(() => api.setPassword(current, next).then(reload), "Password saved. Other devices are logged out.")) {
      setCurrent("");
      setNext("");
    }
  };
  return (
    <Block title="Password" about={user.has_password ? "Changing it logs out your other devices." : "You log in with Google. A password gives you a second way in."}>
      <form className="stack" onSubmit={save}>
        {user.has_password && <PasswordField label="Current password" value={current} onChange={setCurrent} />}
        <PasswordField label="New password" isNew value={next} onChange={setNext} />
        <div className="actions start"><button type="submit" disabled={busy}>{user.has_password ? "Change password" : "Set password"}</button></div>
        {result}
      </form>
    </Block>
  );
}

function Devices() {
  const { busy, run, result } = useSave();
  return (
    <Block title="Other devices" about="For when you forgot to log out somewhere.">
      <button className="secondary" disabled={busy} onClick={() => run(api.endOtherSessions, "Logged out everywhere else.")}>Log out other devices</button>
      {result}
    </Block>
  );
}

function Remove() {
  const user = useUser();
  const [open, setOpen] = useState(false);
  const [password, setPassword] = useState("");
  const { busy, run, result } = useSave();
  const remove = async () => {
    if (await run(() => api.deleteAccount(password), "")) location.assign("/");
  };
  return (
    <Block title="Delete account" about="Removes your trips, plans, preferences and share links. This cannot be undone.">
      <button className="secondary danger" onClick={() => setOpen(true)}>Delete my account</button>
      {open && (
        <Confirm title="Delete your account?" action="Delete everything" busy={busy} onYes={remove} onClose={() => setOpen(false)}>
          <p>All trips and plans for {user.email} are deleted for good.</p>
          {user.has_password && <PasswordField label="Your password" value={password} onChange={setPassword} />}
          {result}
        </Confirm>
      )}
    </Block>
  );
}
