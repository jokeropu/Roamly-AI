import { createContext, type ReactNode, useCallback, useContext, useEffect, useState } from "react";
import { ApiError, api, SIGNED_OUT, message, type SignInOptions, type User } from "./api";

type Session = {
  user: User | null;
  options: SignInOptions;
  setUser: (u: User | null) => void;
  reload: () => Promise<void>;
};

const Context = createContext<Session | null>(null);

export function useSession() {
  const s = useContext(Context);
  if (!s) throw new Error("no session");
  return s;
}

/** For pages behind the sign-in, where there is always a user. */
export function useUser() {
  const { user } = useSession();
  if (!user) throw new Error("no user");
  return user;
}

export function SessionProvider({ children, waiting }: { children: ReactNode; waiting: ReactNode }) {
  const [user, setUser] = useState<User | null>();
  const [options, setOptions] = useState<SignInOptions>();
  const [error, setError] = useState("");
  const reload = useCallback(async () => {
    try {
      setUser(await api.me());
    } catch (e) {
      if (e instanceof ApiError && e.status === 401) setUser(null);
      else throw e;
    }
  }, []);
  const start = useCallback(() => {
    setError("");
    Promise.all([reload(), api.loginOptions().then(setOptions)]).catch((e) => setError(message(e)));
  }, [reload]);
  useEffect(start, [start]);
  useEffect(() => {
    const out = () => setUser(null);
    window.addEventListener(SIGNED_OUT, out);
    return () => window.removeEventListener(SIGNED_OUT, out);
  }, []);

  if (error) {
    return (
      <main className="narrow center">
        <p role="alert" className="error">{error}</p>
        <button onClick={start}>Try again</button>
      </main>
    );
  }
  if (user === undefined || !options) return waiting;
  return <Context value={{ user, options, setUser, reload }}>{children}</Context>;
}

// What a person was doing before they had to sign in. Google sign-in leaves the page, so it is kept in the browser tab.
const NEXT = "roamly-next";
const DRAFT = "roamly-draft";

function keep(key: string, value: string) {
  try {
    if (value) sessionStorage.setItem(key, value);
    else sessionStorage.removeItem(key);
  } catch {
    // Storage can be turned off. The person then starts from the first page.
  }
}
function kept(key: string) {
  try {
    return sessionStorage.getItem(key) ?? "";
  } catch {
    return "";
  }
}

export const nextPage = {
  set: (path: string) => keep(NEXT, path),
  /** Only a path inside Roamly, never another website. */
  get: () => (/^\/(?!\/)/.test(kept(NEXT)) ? kept(NEXT) : ""),
  clear: () => keep(NEXT, ""),
};
export const draft = { set: (text: string) => keep(DRAFT, text), get: () => kept(DRAFT), clear: () => keep(DRAFT, "") };
