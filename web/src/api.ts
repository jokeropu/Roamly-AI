export type User = { id: string; email: string; name: string; confirmed: boolean; has_password: boolean; has_google: boolean };
export type SignInOptions = { google: boolean; dev: boolean; email: boolean };
export type TripStatus = "planning" | "needs_input" | "draft" | "approved" | "refused" | "failed" | "cancelled";
export type Trip = { id: string; title: string; request_text: string; status: TripStatus; created_at: string; updated_at: string; approved_version: number | null };
export type Question = { id: string; text: string; missing: string[] };
export type Run = {
  id: string;
  status: "queued" | "running" | "waiting" | "succeeded" | "refused" | "failed" | "cancelled";
  question: Question | null;
  error: string | null;
  change: string | null;
};
export type Flight = {
  id: string;
  airline: string;
  numbers: string;
  from: string;
  to: string;
  depart_at: string;
  arrive_at: string;
  minutes: number;
  stops: number;
  price: number;
  currency: string;
  round_trip: boolean;
  price_covers: string;
  source: string;
  source_url: string;
  checked_at: string;
};
export type Hotel = {
  id: string;
  name: string;
  address: string;
  stars?: number;
  rating?: number;
  room: string;
  board: string;
  refundable: boolean;
  nights: number;
  rooms: number;
  total: number;
  pay_at_hotel: number;
  fee_currency?: string;
  currency: string;
  source: string;
  source_url: string;
  checked_at: string;
};
export type Costs = {
  currency: string;
  lines: { kind: string; label: string; amount: number | null }[];
  total: number;
  missing: string[];
  not_counted: string;
  rates: { from: string; to: string; rate: number; date: string }[];
  budget: number | null;
  budget_note?: string;
  // The writer's guesses, which are not in the total.
  estimate?: { lines: { label: string; amount: number }[]; total: number; note?: string } | null;
  left?: number;
  left_per_person_per_day?: number;
};
export type Weather = {
  kind: "forecast" | "last_year";
  min_c: number;
  max_c: number;
  rain_chance?: number;
  rain_mm?: number;
};
export type PlanItem = {
  start: string;
  end: string;
  title: string;
  kind: string;
  note: string;
  checked: boolean;
  place: { name: string; address: string; about?: string; lat: number; lon: number } | null;
};
export type Plan = {
  title: string;
  summary: string;
  flight: Flight | null;
  other_flights: Flight[];
  // Plans saved by the first version do not have the next four.
  hotel?: Hotel | null;
  other_hotels?: Hotel[];
  costs?: Costs;
  review?: { done: boolean; problems: string[] };
  days: { date: string; title: string; items: PlanItem[]; weather: Weather | null }[];
  tips: { text: string; page: { title: string; url: string } | null }[];
  sources: { name: string; url: string; checked_at: string }[];
  notices: string[];
  // Only on a plan made by changing an earlier one.
  change?: string;
  differences?: string[];
  sample: boolean;
  team?: { agents: string[]; reason: string } | null;
};
export type PlanVersion = { id: string; version: number; plan: Plan; created_at: string };
export type VersionInfo = { id: string; version: number; change: string | null; created_at: string };
export type TripDetail = { trip: Trip; run: Run | null; plan: PlanVersion | null; versions: VersionInfo[]; share: Share | null };
export type Share = { token: string; version: number };
export type Preferences = { home_city: string; diet: string; pace: string; budget_style: string; needs: string };
export type MapSettings = { tiles: string; credit: string };
export type Usage = { plans: number; plans_limit: number; limited: boolean };
export type RunEvent = {
  seq: number;
  type: string;
  data: { agent?: string; label?: string; summary?: string; reason?: string; ok?: boolean };
};

export class ApiError extends Error {
  constructor(
    public status: number,
    message: string,
  ) {
    super(message);
  }
}

export const SIGNED_OUT = "roamly-signed-out";
export const WAKING = "roamly-waking";

const WAKE_SECONDS = 150;
const ASLEEP = "Roamly is still waking up. Please try again in a minute.";
const pause = (ms: number) => new Promise((done) => setTimeout(done, ms));

async function send(method: string, path: string, body?: unknown) {
  let res: Response;
  try {
    res = await fetch(`/api${path}`, {
      method,
      headers: body === undefined ? undefined : { "Content-Type": "application/json" },
      body: body === undefined ? undefined : JSON.stringify(body),
    });
  } catch {
    throw new ApiError(0, "Roamly could not be reached. Check your connection and try again.");
  }
  const data = res.status === 204 ? null : await res.json().catch(() => null);
  // Free hosting puts Roamly to sleep, and until it is awake the host answers with an error page of its own.
  const asleep = [502, 503, 504].includes(res.status) && (!data || res.headers.has("Retry-After"));
  return { res, data, asleep };
}

const awake = () =>
  fetch("/readyz", { cache: "no-store" }).then(
    (r) => r.ok,
    () => false,
  );

// Requests that wait at the same time share one wait, and the app shows one message.
let waiting: Promise<boolean> | null = null;
function wakeUp(): Promise<boolean> {
  waiting ??= (async () => {
    window.dispatchEvent(new CustomEvent(WAKING, { detail: true }));
    try {
      for (const end = Date.now() + WAKE_SECONDS * 1000; Date.now() < end; await pause(2000)) if (await awake()) return true;
      return false;
    } finally {
      waiting = null;
      window.dispatchEvent(new CustomEvent(WAKING, { detail: false }));
    }
  })();
  return waiting;
}

async function call<T>(method: string, path: string, body?: unknown): Promise<T> {
  let { res, data, asleep } = await send(method, path, body);
  for (let tries = 0; asleep && tries < 3; tries++) {
    // Only a request that surely did not arrive, or that does no harm twice, is sent again.
    if (method !== "GET" && path !== "/auth/login" && (await awake()))
      throw new ApiError(res.status, "The connection was lost for a moment. Check if it worked before you try again.");
    if (!(await wakeUp())) break;
    ({ res, data, asleep } = await send(method, path, body));
  }
  if (asleep) throw new ApiError(res.status, ASLEEP);
  // The session ended while the page was open, so the app asks to log in again.
  if (res.status === 401 && path !== "/me" && !path.startsWith("/auth/")) window.dispatchEvent(new Event(SIGNED_OUT));
  if (!res.ok) throw new ApiError(res.status, data?.error ?? "Something went wrong. Please try again.");
  return data as T;
}

export const api = {
  me: () => call<User>("GET", "/me"),
  loginOptions: () => call<SignInOptions>("GET", "/auth/options"),
  signUp: (name: string, email: string, password: string) => call<User>("POST", "/auth/signup", { name, email, password }),
  login: (email: string, password: string) => call<User>("POST", "/auth/login", { email, password }),
  forgot: (email: string) => call<null>("POST", "/auth/forgot", { email }),
  reset: (token: string, password: string) => call<User>("POST", "/auth/reset", { token, password }),
  confirm: (token: string) => call<null>("POST", "/me/confirm", { token }),
  sendConfirm: () => call<null>("POST", "/me/confirm/send"),
  rename: (name: string) => call<User>("PATCH", "/me", { name }),
  setPassword: (current: string, password: string) => call<null>("PUT", "/me/password", { current, password }),
  endOtherSessions: () => call<null>("POST", "/me/sessions/end"),
  deleteAccount: (password: string) => call<null>("POST", "/me/delete", { password }),
  devLogin: (email: string) => call<null>("POST", "/auth/dev", { email }),
  logout: () => call<null>("POST", "/auth/logout"),
  trips: () => call<{ trips: Trip[] }>("GET", "/trips").then((r) => r.trips),
  createTrip: (request: string) => call<{ trip_id: string }>("POST", "/trips", { request }),
  trip: (id: string) => call<TripDetail>("GET", `/trips/${id}`),
  deleteTrip: (id: string) => call<null>("DELETE", `/trips/${id}`),
  answer: (id: string, question_id: string, answer: string) =>
    call<{ run_id: string }>("POST", `/trips/${id}/messages`, { question_id, answer }),
  plan: (id: string) => call<PlanVersion>("GET", `/plans/${id}`),
  approve: (planId: string) => call<null>("POST", `/plans/${planId}/decision`, { action: "approve" }),
  revise: (planId: string, change: string) =>
    call<{ run_id: string }>("POST", `/plans/${planId}/decision`, { action: "revise", change }),
  sharePlan: (planId: string) => call<Share>("POST", `/plans/${planId}/share`),
  stopSharing: (tripId: string) => call<null>("DELETE", `/trips/${tripId}/share`),
  shared: (token: string) => call<{ plan: Plan }>("GET", `/shared/${encodeURIComponent(token)}`).then((r) => r.plan),
  preferences: () => call<Preferences>("GET", "/preferences"),
  savePreferences: (p: Preferences) => call<Preferences>("PUT", "/preferences", p),
  deletePreferences: () => call<null>("DELETE", "/preferences"),
  map: () => call<MapSettings>("GET", "/map"),
  usage: () => call<Usage>("GET", "/usage"),
  cancel: (runId: string) => call<null>("POST", `/runs/${runId}/cancel`),
};

export const message = (e: unknown) => (e instanceof Error ? e.message : "Something went wrong.");
