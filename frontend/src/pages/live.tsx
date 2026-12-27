import { Bus, RefreshCw } from "lucide-react";
import { useEffect, useRef, useState } from "react";
import { Link } from "react-router";
import { useMe } from "../api/auth";
import { type BoardBus, type Position, useLiveBoard } from "../api/live";
import { formatTime } from "../lib/dates";
import { loadMaps } from "../lib/maps";
import { useVocab } from "../lib/vocab";
import { InspectorKV, InspectorSection, SplitWorkspace, useInspector } from "../shell/inspector";
import { type OsmMarker, OsmSlippyMap } from "../shell/osm-map";
import { EmptyState, ErrorBanner, LoadingTable, PageHeader, TableWrap } from "../shell/ui";

/** A fix older than this shows as stale (units send every 10 s moving, every 60 s parked). */
const STALE_MS = 3 * 60_000;

type BusStateKey = "on_trip" | "online" | "stale" | "offline";

function state(
  b: BoardBus,
  now: number,
  liveEnabled: boolean,
): { key: BusStateKey; text: string; dotCls: string; badgeCls: string } {
  const pos: Position = b.position;
  if (!b.online) {
    return { key: "offline", text: "Offline", dotCls: "dotc dotc-muted", badgeCls: "bd bd-gray" };
  }
  if (liveEnabled && pos && now - new Date(pos.at).getTime() > STALE_MS) {
    return {
      key: "stale",
      text: "Stale fix",
      dotCls: "dotc dotc-amber",
      badgeCls: "bd bd-yellow",
    };
  }
  if (b.trip) {
    return {
      key: "on_trip",
      text: "On trip",
      dotCls: "dotc dotc-green live-pulse",
      badgeCls: "bd bd-green",
    };
  }
  return {
    key: "online",
    text: "Online",
    dotCls: "dotc dotc-blue live-pulse",
    badgeCls: "bd bd-blue",
  };
}

/**
 * `/live`: 62% / 38% Master-Detail fleet live workspace (M8R.35, ADR A41).
 * The map mounts only when `features.live_location` is on and a Maps key is configured;
 * otherwise only the live list and Bus Inspector render (zero broken-map info banner).
 */
export function LivePage() {
  const me = useMe();
  const v = useVocab();
  const board = useLiveBoard();
  const buses = board.data?.items ?? [];
  const now = board.dataUpdatedAt || 0;
  const liveEnabled = Boolean(me.data?.features?.live_location);
  const mapsKey = liveEnabled ? board.data?.maps_key : undefined;

  const inspector = useInspector(["status", "trip"] as const);
  const inspectorOpen = inspector.inspectId != null;
  const inspected =
    inspector.inspectId != null
      ? (buses.find((b) => b.bus.id === inspector.inspectId) ?? null)
      : null;

  const counts = { on_trip: 0, online: 0, stale: 0, offline: 0 };
  for (const b of buses) {
    const k = state(b, now, liveEnabled).key;
    if (k === "on_trip") counts.on_trip++;
    else if (k === "online") counts.online++;
    else if (k === "stale") counts.stale++;
    else counts.offline++;
  }

  const inspectedState = inspected ? state(inspected, now, liveEnabled) : null;

  return (
    <>
      <PageHeader
        title="Live"
        subtitle="Buses in your scope, refreshed every 10 seconds."
        actions={
          <button
            className="btn btn-outline"
            type="button"
            disabled={board.isFetching}
            onClick={() => board.refetch()}
          >
            <RefreshCw
              size={15}
              className={board.isFetching ? "sf-spin" : undefined}
              aria-hidden="true"
            />
            Refresh
          </button>
        }
      />
      {board.error && <ErrorBanner message={board.error.message} />}
      {board.data && buses.length > 0 && (
        <div className="status-pills num">
          <span className="status-pill">
            <span className="dotc dotc-green" aria-hidden="true" />
            On trip: {counts.on_trip}
          </span>
          <span className="status-pill">
            <span className="dotc dotc-blue" aria-hidden="true" />
            Online: {counts.online}
          </span>
          {liveEnabled && (
            <span className="status-pill">
              <span className="dotc dotc-amber" aria-hidden="true" />
              Stale fix: {counts.stale}
            </span>
          )}
          <span className="status-pill">
            <span className="dotc dotc-muted" aria-hidden="true" />
            Offline: {counts.offline}
          </span>
        </div>
      )}

      <SplitWorkspace
        open={inspectorOpen}
        onClose={inspector.closeInspector}
        ariaLabel="Bus inspector"
        title={inspected ? inspected.bus.label : inspector.inspectId != null ? `Bus #${inspector.inspectId}` : undefined}
        subtitle={inspected ? inspected.bus.reg_no : undefined}
        badge={
          inspectedState ? (
            <span className={inspectedState.badgeCls}>
              {inspectedState.text}
            </span>
          ) : undefined
        }
        tabs={[
          { key: "status", label: "Status" },
          { key: "trip", label: "Trip" },
        ]}
        activeTab={inspector.activeTab}
        onTabChange={inspector.setTab}
        inspector={
          inspected && inspectedState ? (
            <BusInspectorBody
              bus={inspected}
              busState={inspectedState}
              activeTab={inspector.activeTab}
              liveEnabled={liveEnabled}
            />
          ) : (
            <InspectorSection title="Bus details">
              <p className="mut fs13">This bus is not currently in your live scope.</p>
            </InspectorSection>
          )
        }
      >
        {liveEnabled &&
          (mapsKey ? (
            <BusMap
              mapsKey={mapsKey}
              buses={buses}
              focus={inspector.inspectId}
              onSelectBus={(id) => inspector.openInspector(id)}
            />
          ) : (
            <OsmFleetBoardMap
              buses={buses}
              focus={inspector.inspectId}
              onSelectBus={(id) => inspector.openInspector(id)}
            />
          ))}
        <section className={liveEnabled ? "card mt12" : "card"}>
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
                    {liveEnabled && <th>Speed</th>}
                    {liveEnabled && <th>Last fix</th>}
                  </tr>
                </thead>
                <tbody>
                  {buses.map((b) => {
                    const s = state(b, now, liveEnabled);
                    const pos: Position = b.position;
                    const selected = b.bus.id === inspector.inspectId;
                    return (
                      <tr
                        key={b.bus.id}
                        className={selected ? "tr-selectable tr-selected" : "tr-selectable"}
                        tabIndex={0}
                        aria-selected={selected}
                        onClick={() => inspector.openInspector(b.bus.id)}
                        onKeyDown={(e) => {
                          if (e.target !== e.currentTarget) return;
                          if (e.key === "Enter" || e.key === " ") {
                            e.preventDefault();
                            inspector.openInspector(b.bus.id);
                          }
                        }}
                      >
                        <td>
                          <div className="row" style={{ gap: 8, flexWrap: "wrap" }}>
                            <span className="b">{b.bus.label}</span>
                            <span className="mut fs12 m5 num">{b.bus.reg_no}</span>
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
                            <span className={s.dotCls} aria-hidden="true" />
                            {s.text}
                          </span>
                        </td>
                        {liveEnabled && (
                          <td className="num nowrap">
                            {pos?.speed_kmh != null ? `${Math.round(pos.speed_kmh)} km/h` : "—"}
                          </td>
                        )}
                        {liveEnabled && (
                          <td className="num nowrap">
                            {pos ? formatTime(pos.at) : b.online ? "No GPS fix yet" : "—"}
                          </td>
                        )}
                      </tr>
                    );
                  })}
                </tbody>
              </table>
            </TableWrap>
          )}
        </section>
      </SplitWorkspace>
    </>
  );
}

function BusInspectorBody(props: {
  bus: BoardBus;
  busState: { key: BusStateKey; text: string; dotCls: string; badgeCls: string };
  activeTab: "status" | "trip";
  liveEnabled: boolean;
}) {
  const v = useVocab();
  const { bus: b, busState } = props;
  const pos: Position = b.position;

  if (props.activeTab === "trip") {
    if (!b.trip) {
      return (
        <InspectorSection title="Running trip">
          <p className="mut fs13">No trip running on this bus right now.</p>
          <div className="mt12">
            <Link className="btn btn-outline btn-sm" to={`/fleet?inspect=${b.bus.id}`}>
              Open in Fleet
            </Link>
          </div>
        </InspectorSection>
      );
    }
    const dir = b.trip.route.direction === "to_school" ? v.toDest : v.fromDest;
    return (
      <InspectorSection title="Running trip">
        <InspectorKV
          items={[
            { label: "Route", value: `${b.trip.route.code} · ${b.trip.route.name}` },
            { label: "Direction", value: dir },
            {
              label: "Started",
              value: b.trip.started_at ? formatTime(b.trip.started_at) : "—",
              mono: Boolean(b.trip.started_at),
            },
          ]}
        />
        <div className="row mt12" style={{ gap: 8, flexWrap: "wrap" }}>
          <Link className="btn btn-primary btn-sm" to={`/trips?inspect=${b.trip.id}`}>
            Open trip
          </Link>
          <Link className="btn btn-outline btn-sm" to={`/fleet?inspect=${b.bus.id}`}>
            Open in Fleet
          </Link>
        </div>
      </InspectorSection>
    );
  }

  return (
    <>
      <InspectorSection title="Unit & telemetry">
        <InspectorKV
          items={[
            { label: "State", value: busState.text },
            { label: "Fleet status", value: b.status === "active" ? "Active" : "Off road" },
            {
              label: "Last fix",
              value: pos ? formatTime(pos.at) : "—",
              mono: Boolean(pos),
            },
            {
              label: "Speed",
              value: pos?.speed_kmh != null ? `${Math.round(pos.speed_kmh)} km/h` : "—",
              mono: true,
            },
            {
              label: "Heading",
              value: pos?.heading != null ? `${Math.round(pos.heading)}°` : "—",
              mono: true,
            },
          ]}
        />
        {b.online && !pos && (
          <p className="mut fs12 mt12">
            Unit connected without a live GPS fix right now. Rev R units still report door and
            cabin scans before the bus tracker sends a position.
          </p>
        )}
        {!props.liveEnabled && (
          <p className="mut fs12 mt12">
            Live map display is currently switched off for this {v.destLower}.
          </p>
        )}
      </InspectorSection>
      <InspectorSection title="Shortcuts">
        <div className="row" style={{ gap: 8, flexWrap: "wrap" }}>
          {b.trip && (
            <Link className="btn btn-primary btn-sm" to={`/trips?inspect=${b.trip.id}`}>
              Inspect running trip
            </Link>
          )}
          <Link className="btn btn-outline btn-sm" to={`/fleet?inspect=${b.bus.id}`}>
            Open in Fleet
          </Link>
        </div>
      </InspectorSection>
    </>
  );
}

function OsmFleetBoardMap(props: {
  buses: BoardBus[];
  focus: number | null;
  onSelectBus: (busId: number) => void;
}) {
  const withFix = props.buses.filter((b) => b.position != null);
  const markers: OsmMarker[] = withFix.map((b) => ({
    id: b.bus.id,
    lat: b.position?.lat ?? 0,
    lon: b.position?.lon ?? 0,
    label: b.trip ? `${b.bus.label} · ${b.trip.route.code}` : b.bus.label,
    title: `${b.bus.label} (${b.bus.reg_no})`,
    tone: b.online ? (b.trip ? "green" : "blue") : "muted",
    heading: b.position?.heading,
    kind: "bus",
    selected: props.focus === b.bus.id,
  }));
  const focused =
    props.focus != null ? withFix.find((b) => b.bus.id === props.focus)?.position : null;
  return (
    <OsmSlippyMap
      ariaLabel="Live bus map"
      markers={markers}
      focusKey={props.focus}
      focusPoint={focused ? { lat: focused.lat, lon: focused.lon } : null}
      onSelectMarker={(id) => props.onSelectBus(Number(id))}
    />
  );
}

function BusMap(props: {
  mapsKey: string;
  buses: BoardBus[];
  focus: number | null;
  onSelectBus: (busId: number) => void;
}) {
  const el = useRef<HTMLDivElement>(null);
  const map = useRef<google.maps.Map | null>(null);
  const markers = useRef(new Map<number, google.maps.Marker>());
  const fitted = useRef(false);
  const [ready, setReady] = useState(false);
  const [loadError, setLoadError] = useState<string | null>(null);
  const keyRef = useRef(props.mapsKey);
  const onSelectRef = useRef(props.onSelectBus);
  onSelectRef.current = props.onSelectBus;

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
        fillColor: b.online ? (b.trip ? "#137a3e" : "#20309a") : "#94a3b8",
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
        const marker = new google.maps.Marker({ map: map.current, position: at, icon, title });
        const busId = b.bus.id;
        marker.addListener("click", () => onSelectRef.current(busId));
        markers.current.set(busId, marker);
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
      style={{ height: "clamp(300px, 46vh, 440px)", overflow: "hidden" }}
      role="application"
      aria-label="Live bus map"
    />
  );
}
