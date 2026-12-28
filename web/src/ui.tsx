import { type ReactNode, useEffect, useId, useMemo, useRef, useState } from "react";
import { Eye, EyeOff, LoaderCircle, Monitor, Moon, Sun } from "lucide-react";

export function useTitle(title: string) {
  useEffect(() => {
    document.title = title ? `${title} · Roamly AI` : "Roamly AI";
  }, [title]);
}

export function Mark({ size = 30 }: { size?: number }) {
  return <img src="/icon.svg" alt="" width={size} height={size} />;
}

export function Spinner({ label }: { label: string }) {
  return <p className="spinner" role="status"><LoaderCircle aria-hidden />{label}</p>;
}

export function Alert({ children }: { children: ReactNode }) {
  return children ? <p role="alert" className="error">{children}</p> : null;
}

// Sky from top to bottom, the sun, and three ridges from far to near.
const SCENES = [
  ["#ffd9a0", "#f7a072", "#fff3d6", "#b8604f", "#7c3f4c", "#3b2438"],
  ["#bfe6ea", "#7cc4cf", "#fff6cf", "#4c9aa0", "#1f6f73", "#0c4247"],
  ["#d8ecd0", "#9fd0a8", "#fff2b8", "#5da07c", "#2b7257", "#0d4538"],
  ["#5a5f9c", "#d98a8c", "#ffe0a6", "#6b4f80", "#40325f", "#1f1b3b"],
  ["#fbe3b5", "#efc07a", "#fffbe6", "#c98a4b", "#8f5a34", "#4b2f22"],
  ["#17324d", "#3e6c86", "#f5efd2", "#2a516b", "#183a52", "#0b2235"],
] as const;

/** A small number generator, so that a trip always gets the same picture. */
function numbers(seed: string) {
  let h = 2166136261;
  for (const c of seed) h = Math.imul(h ^ c.codePointAt(0)!, 16777619);
  return () => {
    h = (h + 0x6d2b79f5) | 0;
    let t = Math.imul(h ^ (h >>> 15), h | 1);
    t ^= t + Math.imul(t ^ (t >>> 7), t | 61);
    return ((t ^ (t >>> 14)) >>> 0) / 2 ** 32;
  };
}

/** A landscape drawn from a trip's name. */
export function Scene({ seed, scene }: { seed: string; scene?: number }) {
  const id = useId();
  const { colors, sun, ridges, route } = useMemo(() => {
    const next = numbers(seed);
    const colors = SCENES[scene ?? Math.floor(next() * SCENES.length)]!;
    const ridge = (base: number, height: number) => {
      const waves = [1, 2.3, 4.7].map((f) => ({ f: f * (0.8 + next() * 0.5), p: next() * 6.3, a: height / f ** 0.85 }));
      const points = Array.from({ length: 41 }, (_, i) => {
        const y = waves.reduce((sum, w) => sum + Math.sin((i / 40) * Math.PI * w.f + w.p) * w.a, base);
        return `${i * 20},${y.toFixed(1)}`;
      });
      return `M0,320 L${points.join(" L")} L800,320Z`;
    };
    return {
      colors,
      sun: { x: 520 + next() * 180, y: 62 + next() * 50, r: 24 + next() * 14 },
      ridges: [ridge(180, 26), ridge(220, 22), ridge(262, 16)],
      route: `M-10,${(235 + next() * 25).toFixed(0)} C160,${(130 + next() * 40).toFixed(0)} 300,300 470,${(200 + next() * 30).toFixed(0)} S700,120 820,${(150 + next() * 30).toFixed(0)}`,
    };
  }, [seed, scene]);
  return (
    <svg className="scene" viewBox="0 0 800 320" preserveAspectRatio="xMidYMax slice" aria-hidden="true">
      <defs>
        <linearGradient id={id} x1="0" y1="0" x2="0" y2="1">
          <stop offset="0" stopColor={colors[0]} />
          <stop offset="0.75" stopColor={colors[1]} />
        </linearGradient>
      </defs>
      <rect width="800" height="320" fill={`url(#${id})`} />
      <circle cx={sun.x} cy={sun.y} r={sun.r} fill={colors[2]} />
      {ridges.map((d, i) => <path key={i} d={d} fill={colors[3 + i]} />)}
      <path className="route" d={route} fill="none" stroke="#fff" strokeWidth="3" strokeLinecap="round" strokeDasharray="1 11" />
    </svg>
  );
}

export function Field({ label, hint, children }: { label: string; hint?: string; children: ReactNode }) {
  return (
    <label className="field">
      <span>{label}</span>
      {children}
      {hint && <small>{hint}</small>}
    </label>
  );
}

export function PasswordField({ label, value, onChange, isNew = false }: {
  label: string;
  value: string;
  onChange: (v: string) => void;
  isNew?: boolean;
}) {
  const id = useId();
  const [shown, setShown] = useState(false);
  return (
    <div className="field">
      <label htmlFor={id}>{label}</label>
      <div className="with-button">
        <input id={id} type={shown ? "text" : "password"} required maxLength={128} minLength={isNew ? 10 : undefined}
          autoComplete={isNew ? "new-password" : "current-password"} aria-describedby={isNew ? `${id}-hint` : undefined}
          value={value} onChange={(e) => onChange(e.target.value)} />
        <button type="button" className="icon-button" aria-label={shown ? "Hide password" : "Show password"} onClick={() => setShown(!shown)}>
          {shown ? <EyeOff aria-hidden /> : <Eye aria-hidden />}
        </button>
      </div>
      {isNew && <small id={`${id}-hint`}>At least 10 characters. Three or four unrelated words work well.</small>}
    </div>
  );
}

/** Asks before something that cannot be undone. */
export function Confirm({ title, children, action, busy, onYes, onClose }: {
  title: string;
  children: ReactNode;
  action: string;
  busy?: boolean;
  onYes: () => void;
  onClose: () => void;
}) {
  const ref = useRef<HTMLDialogElement>(null);
  const id = useId();
  useEffect(() => {
    const d = ref.current!;
    d.showModal();
    return () => d.close();
  }, []);
  return (
    <dialog ref={ref} aria-labelledby={id} onCancel={(e) => { e.preventDefault(); onClose(); }}>
      <form onSubmit={(e) => { e.preventDefault(); onYes(); }}>
        <h2 id={id}>{title}</h2>
        {children}
        <div className="actions">
          <button type="button" className="secondary" onClick={onClose}>Keep it</button>
          <button type="submit" className="destroy" disabled={busy}>{action}</button>
        </div>
      </form>
    </dialog>
  );
}

export const THEMES = [
  { id: "light dark", label: "Same as device", icon: Monitor },
  { id: "light", label: "Light", icon: Sun },
  { id: "dark", label: "Dark", icon: Moon },
] as const;
export type Theme = (typeof THEMES)[number]["id"];
const THEME = "roamly-theme";

export function savedTheme(): Theme {
  try {
    return THEMES.find((t) => t.id === localStorage.getItem(THEME))?.id ?? "light dark";
  } catch {
    return "light dark";
  }
}
export function applyTheme(t: Theme) {
  document.documentElement.style.colorScheme = t;
  try {
    localStorage.setItem(THEME, t);
  } catch {
    // The choice then lasts until the page is closed.
  }
}
