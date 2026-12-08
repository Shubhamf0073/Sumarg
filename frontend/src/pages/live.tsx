import { useEffect, useRef, useState } from "react";
import { type BoardBus, type Position, useLiveBoard } from "../api/live";
import { formatTime } from "../lib/dates";
import { loadMaps } from "../lib/maps";

/** A fix older than this shows as stale (units send every 10 s moving, every 60 s parked). */
const STALE_MS = 3 * 60_000;

function state(b: BoardBus, now: number): { text: string; color: string } {
  const pos: Position = b.position;
  if (!b.online) return { text: "Offline", color: "#94a3b8" };
  if (!pos) return { text: "No fix yet", color: "#94a3b8" };
  if (now - new Date(pos.at).getTime() > STALE_MS) return { text: "Stale", color: "#f59e0b" };
  if (b.trip) return { text: "On trip", color: "#16a34a" };
  return { text: "Online", color: "#2563eb" };
}

/**
 * `/live`: every bus of the user's scope on a map and in a list, refreshed every 10 s (docs/04
 * "Live"). Positions come from the API's memory; a bus with no fix yet is listed but not drawn.
 * Without a Maps key only the list shows.
 */
export function LivePage() {
  const board = useLiveBoard();
  const buses = board.data?.items ?? [];
  const now = board.dataUpdatedAt || 0;
  const [focus, setFocus] = useState<number | null>(null);

  return (
    <>
      <h1 className="fs20 b mb12">Live</h1>
      {board.error && <p role="alert">{board.error.message}</p>}
      {board.data?.maps_key ? (
        <BusMap mapsKey={board.data.maps_key} buses={buses} focus={focus} />
      ) : (
        board.data && <p className="mut mb12">The map isn't configured here (no Maps key).</p>
      )}
      <section className="card mt12">
        <div className="card-h">
          <span className="card-t">
            {buses.filter((b) => b.trip).length} of {buses.length} buses on a trip
          </span>
          {board.dataUpdatedAt > 0 && (
            <span className="mut fs12" style={{ marginLeft: "auto" }}>
              Updated {formatTime(new Date(board.dataUpdatedAt).toISOString())}
            </span>
          )}
        </div>
        <table className="tbl">
          <thead>
            <tr>
              <th>Bus</th>
              <th>Trip</th>
              <th>Status</th>
              <th>Speed</th>
              <th>Last fix</th>
            </tr>
          </thead>
          <tbody>
            {buses.map((b) => {
              const s = state(b, now);
              const pos: Position = b.position;
              return (
                <tr key={b.bus.id}>
                  <td>
                    {pos ? (
                      <button
                        className="btn btn-outline btn-sm"
                        type="button"
                        onClick={() => setFocus(b.bus.id)}
                      >
                        {b.bus.label}
                      </button>
                    ) : (
                      b.bus.label
                    )}{" "}
                    <span className="mut fs12">{b.bus.reg_no}</span>
                  </td>
                  <td>
                    {b.trip ? (
                      <>
                        {b.trip.route.code} {b.trip.route.name}
                        <span className="mut fs12">
                          {" "}
                          {b.trip.route.direction === "to_school" ? "to school" : "from school"}
                        </span>
                      </>
                    ) : (
                      <span className="mut">—</span>
                    )}
                  </td>
                  <td>
                    <span className="row" style={{ gap: 6 }}>
                      <span className="dotc" style={{ background: s.color }} />
                      {s.text}
                    </span>
                  </td>
                  <td>{pos?.speed_kmh != null ? `${Math.round(pos.speed_kmh)} km/h` : "—"}</td>
                  <td>{pos ? formatTime(pos.at) : "—"}</td>
                </tr>
              );
            })}
            {board.isSuccess && buses.length === 0 && (
              <tr>
                <td colSpan={5} className="mut">
                  No buses yet.
                </td>
              </tr>
            )}
          </tbody>
        </table>
      </section>
    </>
  );
}

function BusMap(props: { mapsKey: string; buses: BoardBus[]; focus: number | null }) {
  const el = useRef<HTMLDivElement>(null);
  const map = useRef<google.maps.Map | null>(null);
  const markers = useRef(new Map<number, google.maps.Marker>());
  const fitted = useRef(false);
  const [ready, setReady] = useState(false);
  const [loadError, setLoadError] = useState<string | null>(null);
  const keyRef = useRef(props.mapsKey);

  useEffect(() => {
    let cancelled = false;
    loadMaps(keyRef.current)
      .then(([{ Map: GoogleMap }]) => {
        if (cancelled || !el.current) return;
        map.current = new GoogleMap(el.current, {
          center: { lat: 23.03, lng: 72.58 },
          zoom: 11,
          clickableIcons: false,
          streetViewControl: false,
        });
        setReady(true);
      })
      .catch(
        () => !cancelled && setLoadError("The map couldn't load. The list below still updates."),
      );
    return () => {
      cancelled = true;
    };
  }, []);

  // One marker per bus with a fix, moved in place on each refresh; the first fixes set the view.
  useEffect(() => {
    if (!ready || !map.current) return;
    const seen = new Set<number>();
    const bounds = new google.maps.LatLngBounds();
    for (const b of props.buses) {
      const pos: Position = b.position;
      if (!pos) continue;
      seen.add(b.bus.id);
      const at = { lat: pos.lat, lng: pos.lon };
      bounds.extend(at);
      const icon = {
        path: google.maps.SymbolPath.FORWARD_CLOSED_ARROW,
        scale: 5,
        rotation: pos.heading ?? 0,
        fillColor: b.online ? (b.trip ? "#16a34a" : "#2563eb") : "#94a3b8",
        fillOpacity: 1,
        strokeColor: "#fff",
        strokeWeight: 1.5,
      };
      const title = `${b.bus.label}${b.trip ? ` · ${b.trip.route.code}` : ""}`;
      const m = markers.current.get(b.bus.id);
      if (m) {
        m.setPosition(at);
        m.setIcon(icon);
        m.setTitle(title);
      } else {
        markers.current.set(
          b.bus.id,
          new google.maps.Marker({ map: map.current, position: at, icon, title }),
        );
      }
    }
    for (const [id, m] of markers.current) {
      if (!seen.has(id)) {
        m.setMap(null);
        markers.current.delete(id);
      }
    }
    if (!fitted.current && !bounds.isEmpty()) {
      map.current.fitBounds(bounds, 48);
      if ((map.current.getZoom() ?? 0) > 15) map.current.setZoom(15);
      fitted.current = true;
    }
  }, [ready, props.buses]);

  useEffect(() => {
    if (!ready || !map.current || props.focus == null) return;
    const m = markers.current.get(props.focus);
    const p = m?.getPosition();
    if (p) {
      map.current.panTo(p);
      map.current.setZoom(15);
    }
  }, [ready, props.focus]);

  if (loadError) return <p role="alert">{loadError}</p>;
  return (
    <div
      ref={el}
      className="card"
      style={{ height: 460 }}
      role="application"
      aria-label="Live bus map"
    />
  );
}
