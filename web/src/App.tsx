import { useEffect, useRef, useState } from "react";
import { Link, Navigate, NavLink, Outlet, Route, Routes, useLocation } from "react-router-dom";
import { LogOut, Settings } from "lucide-react";
import { api, message, WAKING } from "./api";
import { ConfirmPage, DevMail, ForgotPage, LoginPage, ResetPage, SignUpPage } from "./AuthPages";
import { Home, TripsPage } from "./Home";
import { Landing } from "./Landing";
import { PrivacyPage } from "./PrivacyPage";
import { SessionProvider, nextPage, useSession, useUser } from "./session";
import { SettingsPage } from "./SettingsPage";
import { SharedPage } from "./SharedPage";
import { TripPage } from "./TripPage";
import { applyTheme, Mark, savedTheme, Spinner, THEMES } from "./ui";

/** A shared plan needs no account, so it is decided before anything asks who is signed in. */
export function App() {
  return (
    <>
      <Routes>
        <Route path="/shared/:token" element={<SharedPage />} />
        <Route path="*" element={<Everything />} />
      </Routes>
      <WakingNote />
    </>
  );
}

/** Says why a request takes long while free hosting starts Roamly again. */
function WakingNote() {
  const [waking, setWaking] = useState(false);
  useEffect(() => {
    const change = (e: Event) => setWaking((e as CustomEvent<boolean>).detail);
    window.addEventListener(WAKING, change);
    return () => window.removeEventListener(WAKING, change);
  }, []);
  if (!waking) return null;
  return (
    <div className="waking no-print" role="status">
      <p>Roamly is waking up. This can take a minute, and then it goes on by itself.</p>
    </div>
  );
}

function Everything() {
  return (
    <SessionProvider waiting={<main className="narrow center"><Mark size={52} /><Spinner label="Loading…" /></main>}>
      <Pages />
    </SessionProvider>
  );
}

function Pages() {
  const { user } = useSession();
  const { pathname, hash } = useLocation();
  useEffect(() => {
    if (user && pathname + hash === nextPage.get()) nextPage.clear();
  }, [user, pathname, hash]);
  useEffect(() => {
    void window.scrollTo(0, 0); // newer browsers return a promise, which an effect must not
  }, [pathname]);
  return (
    <Routes>
      <Route path="/login" element={<LoginPage />} />
      <Route path="/signup" element={<SignUpPage />} />
      <Route path="/forgot" element={<ForgotPage />} />
      <Route path="/reset" element={<ResetPage />} />
      {!user && <Route path="/" element={<Landing />} />}
      {!user && <Route path="/privacy" element={<PrivacyPage />} />}
      <Route path="/confirm" element={<ConfirmPage />} />
      <Route element={user ? <Shell /> : <ToLogin />}>
        <Route path="/" element={<Home />} />
        <Route path="/trips" element={<TripsPage />} />
        <Route path="/trips/:id" element={<TripPage />} />
        <Route path="/settings" element={<SettingsPage />} />
        <Route path="/preferences" element={<Navigate to="/settings" replace />} />
        <Route path="/privacy" element={<PrivacyPage />} />
        <Route path="*" element={<main className="narrow center"><h1>Page not found</h1><Link className="button" to="/">Plan a trip</Link></main>} />
      </Route>
    </Routes>
  );
}

function ToLogin() {
  const { pathname, hash } = useLocation();
  nextPage.set(pathname + hash);
  return <Navigate to="/login" replace />;
}

function Shell() {
  const { pathname } = useLocation();
  const next = nextPage.get();
  // Google sign-in always returns to the first page. Go on to where the person was heading.
  if (next && pathname === "/" && next !== "/") return <Navigate to={next} replace />;
  return (
    <>
      <header className="bar">
        <Link to="/" className="brand"><Mark /><span>Roamly AI</span></Link>
        <nav aria-label="Main">
          <NavLink to="/" end>New trip</NavLink>
          <NavLink to="/trips">Trips</NavLink>
        </nav>
        <AccountMenu key={pathname} />
      </header>
      <ConfirmBanner />
      <Outlet />
    </>
  );
}

function AccountMenu() {
  const user = useUser();
  const [open, setOpen] = useState(false);
  const [theme, setTheme] = useState(savedTheme);
  const box = useRef<HTMLDivElement>(null);
  const button = useRef<HTMLButtonElement>(null);
  useEffect(() => {
    if (!open) return;
    const away = (e: PointerEvent) => !box.current?.contains(e.target as Node) && setOpen(false);
    const key = (e: KeyboardEvent) => {
      if (e.key !== "Escape") return;
      setOpen(false);
      button.current?.focus();
    };
    document.addEventListener("pointerdown", away);
    document.addEventListener("keydown", key);
    return () => {
      document.removeEventListener("pointerdown", away);
      document.removeEventListener("keydown", key);
    };
  }, [open]);
  const name = user.name || user.email;
  // Loading the first page again also drops everything this tab still knew about the person.
  const logOut = () => api.logout().then(() => location.assign("/"), () => location.reload());
  return (
    <div className="account" ref={box}>
      <button ref={button} className="avatar" aria-label="Your account" aria-expanded={open} aria-controls="account-menu" onClick={() => setOpen(!open)}>
        {[...name][0]?.toUpperCase()}
      </button>
      {open && (
        <div className="menu" id="account-menu">
          <p><strong>{name}</strong><span className="quiet">{user.email}</span></p>
          <fieldset className="themes">
            <legend>Colours</legend>
            {THEMES.map(({ id, label, icon: Icon }) => (
              <label key={id} title={label}>
                <input type="radio" name="theme" checked={theme === id} aria-label={label} onChange={() => { setTheme(id); applyTheme(id); }} />
                <Icon aria-hidden />
              </label>
            ))}
          </fieldset>
          <Link to="/settings"><Settings aria-hidden />Settings</Link>
          <button onClick={logOut}><LogOut aria-hidden />Log out</button>
        </div>
      )}
    </div>
  );
}

function ConfirmBanner() {
  const user = useUser();
  const { options } = useSession();
  const [note, setNote] = useState("");
  const [busy, setBusy] = useState(false);
  if (user.confirmed || !options.email) return null;
  const send = () => {
    setBusy(true);
    api.sendConfirm().then(() => setNote("Sent. Check your spam folder too.")).catch((e) => setNote(message(e))).finally(() => setBusy(false));
  };
  return (
    <div className="confirm-banner no-print">
      <p>Open the link sent to <strong>{user.email}</strong> to plan more than a few trips a day.</p>
      {note ? <p role="status">{note}</p> : <button className="plain" disabled={busy} onClick={send}>Send it again</button>}
      {options.dev && <DevMail email={user.email} />}
    </div>
  );
}
