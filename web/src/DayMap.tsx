import L from "leaflet";
import "leaflet/dist/leaflet.css";
import { useEffect, useRef, useState } from "react";
import { api, type MapSettings, type Plan } from "./api";
import { day } from "./PlanView";

type Stop = { n: number; at: [number, number]; name: string };

/** Numbered stops for one day, in visiting order. The thin line shows the order, not the route. */
export default function DayMap({ days }: { days: Plan["days"] }) {
  const mapped = days.map((d) => ({
    date: d.date,
    stops: d.items.flatMap((i) => (i.place && (i.place.lat || i.place.lon) ? [{ at: [i.place.lat, i.place.lon], name: i.place.name }] : []))
      .map((s, n) => ({ ...s, n: n + 1 }) as Stop),
  })).filter((d) => d.stops.length > 0);
  const [settings, setSettings] = useState<MapSettings>();
  const [date, setDate] = useState(mapped[0]?.date);
  const box = useRef<HTMLDivElement>(null);
  const current = mapped.find((d) => d.date === date) ?? mapped[0];
  useEffect(() => {
    api.map().then(setSettings).catch(() => {}); // the plan is complete without its map
  }, []);
  useEffect(() => {
    if (!box.current || !settings?.tiles || !current) return;
    const map = L.map(box.current, { scrollWheelZoom: false });
    L.tileLayer(settings.tiles, {
      maxZoom: 19,
      attribution: settings.tiles.includes("tile.openstreetmap.org")
        ? `<a href="https://www.openstreetmap.org/copyright" target="_blank" rel="noopener">${text(settings.credit)}</a>`
        : text(settings.credit),
      referrerPolicy: "strict-origin-when-cross-origin", // OpenStreetMap needs to see which site asks
    }).addTo(map);
    const points = current.stops.map((s) => s.at);
    L.polyline(points, { color: "#0f5c6e", weight: 2, dashArray: "4 6" }).addTo(map);
    for (const s of current.stops) {
      const icon = L.divIcon({ className: "pin", html: String(s.n), iconSize: [28, 28] });
      L.marker(s.at, { icon, title: s.name, alt: `${s.n}. ${s.name}` }).bindPopup(text(s.name)).addTo(map);
    }
    map.fitBounds(L.latLngBounds(points), { padding: [40, 40], maxZoom: 15 });
    return () => void map.remove();
  }, [settings, current?.date, days]);
  if (!settings?.tiles || !current) return null;
  return (
    <section className="map-section" id="map">
      <h2>Map</h2>
      <div className="ideas" role="group" aria-label="Day on the map">
        {mapped.map((d) => (
          <button key={d.date} className="idea" aria-pressed={d.date === current.date} onClick={() => setDate(d.date)}>{day(d.date)}</button>
        ))}
      </div>
      <p className="quiet">Stops are numbered in order. The line is not a route.</p>
      <div ref={box} className="map" />
    </section>
  );
}

/** Leaflet treats strings as HTML, and place names come from outside. */
function text(s: string) {
  const e = document.createElement("span");
  e.textContent = s;
  return e.outerHTML;
}
