import { Bus, MapPin, RefreshCw } from "lucide-react";
import { useEffect, useRef, useState } from "react";
import { type BoardBus, type Position, useLiveBoard } from "../api/live";
import { formatTime } from "../lib/dates";
import { loadMaps } from "../lib/maps";
import { useVocab } from "../lib/vocab";
import { EmptyState, ErrorBanner, LoadingTable, PageHeader, TableWrap } from "../shell/ui";

/** A fix older than this shows as stale (units send every 10 s moving, every 60 s parked). */
const STALE_MS = 3 * 60_000;

type BusStateKey = "on_trip" | "online" | "stale" | "offline" | "no_fix";

function state(b: BoardBus, now: number): { key: BusStateKey; text: string; dotCls: string } {
  const pos: Position = b.position;
  if (!b.online) return { key: "offline", text: "Offline", dotCls: "dotc dotc-muted" };
  if (!pos) return { key: "no_fix", text: "No fix yet", dotCls: "dotc dotc-muted" };
  if (now - new Date(pos.at).getTime() > STALE_MS)
    return { key: "stale", text: "Stale", dotCls: "dotc dotc-amber" };
  if (b.trip) return { key: "on_trip", text: "On trip", dotCls: "dotc dotc-green live-pulse" };
  return { key: "online", text: "Online", dotCls: "dotc dotc-blue live-pulse" };
}

/**
 * `/live`: every bus of the user's scope on a map and in a list, refreshed every 10 s (docs/04
 * "Live"). Positions come from the API's memory; a bus with no fix yet is listed but not drawn.
 * Without a Maps key only the list shows.
 */
export function LivePage() {
  const v = useVocab();
  const board = useLiveBoard();
  const buses = board.data?.items ?? [];
  const now = board.dataUpdatedAt || 0;
  const [focus, setFocus] = useState<number | null>(null);

  const counts = { on_trip: 0, online: 0, stale: 0, offline: 0 };
  for (const b of buses) {
    const k = state(b, now).key;
    if (k === "on_trip") counts.on_trip++;
    else if (k === "online") counts.online++;
    else if (k === "stale") counts.stale++;
    else counts.offline++;
  }

  return (
    <>
      <PageHeader
        title="Live"
        subtitle="Positions of buses in your scope, refreshed every 10 seconds."
        actions={
          <button
            className="btn btn-outline"
            type="button"
            disabled={board.isFetching}
            onClick={() => board.refetch()}
          >
            <RefreshCw size={15} aria-hidden="true" />
            Refresh
          </button>
        }
      />
      {board.error && <ErrorBanner message={board.error.message} />}
      {board.data && buses.length > 0 && (
        <div className="status-pills">
          <span className="status-pill">
            <span className="dotc dotc-green" />
            On trip: {counts.on_trip}
          </span>
          <span className="status-pill">
            <span className="dotc dotc-blue" />
            Online: {counts.online}
          </span>
          <span className="status-pill">
            <span className="dotc dotc-amber" />
            Stale: {counts.stale}
          </span>
          <span className="status-pill">
            <span className="dotc dotc-muted" />
            Offline / no fix: {counts.offline}
          </span>
        </div>
      )}
      {board.data?.maps_key ? (
        <BusMap mapsKey={board.data.maps_key} buses={buses} focus={focus} />
      ) : (
        board.data && (
          <ErrorBanner tone="info" message="The map isn't configured here (no Maps key)." />
        )
      )}
      <section className="card mt12">
        <div className="card-h">
          <span className="card-t num">
            {counts.on_trip} of {buses.length} buses on a trip
          </span>
          {board.dataUpdatedAt > 0 && (
            <span className="mut fs12 num">
              Updated {formatTime(new Date(board.dataUpdatedAt).toISOString())}
            </span>
          )}
        </div>
        {board.isPending && !board.data ? (
          <LoadingTable rows={5} cols={5} />
        ) : board.isSuccess && buses.length === 0 ? (
          <EmptyState
            icon={<Bus size={22} />}
            title="No buses yet"
            description="Buses appear here once added to your fleet."
          />
        ) : (
          <TableWrap>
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
                        <div className="row" style={{ gap: 8, flexWrap: "wrap" }}>
                          {pos ? (
                            <button
                              className="btn btn-outline btn-sm"
                              type="button"
                              onClick={() => setFocus(b.bus.id)}
                            >
                              <MapPin size={13} aria-hidden="true" />
                              {b.bus.label}
                            </button>
                          ) : (
                            <span className="b">{b.bus.label}</span>
                          )}
                          <span className="mut fs12 m5">{b.bus.reg_no}</span>
                        </div>
                      </td>
                      <td>
                        {b.trip ? (
                          <>
                            <span className="sb6">{b.trip.route.code}</span> {b.trip.route.name}{" "}
                            <span className="mut fs12">
                              {b.trip.route.direction === "to_school"
                                ? v.toDest.toLowerCase()
                                : v.fromDest.toLowerCase()}
                            </span>
                          </>
                        ) : (
                          <span className="mut">—</span>
                        )}
                      </td>
                      <td>
                        <span className="row nowrap" style={{ gap: 6 }}>
                          <span className={s.dotCls} />
                          {s.text}
                        </span>
                      </td>
                      <td className="num nowrap">
                        {pos?.speed_kmh != null ? `${Math.round(pos.speed_kmh)} km/h` : "—"}
                      </td>
                      <td className="num nowrap">{pos ? formatTime(pos.at) : "—"}</td>
                    </tr>
                  );
                })}
              </tbody>
            </table>
          </TableWrap>
        )}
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

  if (loadError) return <ErrorBanner tone="warn" message={loadError} />;
  return (
    <div
      ref={el}
      className="card"
      style={{ height: "clamp(300px, 48vh, 460px)", overflow: "hidden" }}
      role="application"
      aria-label="Live bus map"
    />
  );
}
