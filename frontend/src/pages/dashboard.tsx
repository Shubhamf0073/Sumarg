import {
  AlertTriangle,
  BusFront,
  Radio,
  RefreshCw,
  Route as RouteIcon,
  ShieldCheck,
} from "lucide-react";
import { useEffect, useMemo, useRef, useState } from "react";
import { Link } from "react-router";
import { useMe } from "../api/auth";
import { useCampuses } from "../api/campuses";
import {
  type DashboardActiveTrip,
  type DashboardOpenAlert,
  useAckFromInbox,
  useDashboard,
} from "../api/inbox";
import { type BoardBus, type Position, useLiveBoard } from "../api/live";
import { type ScanList, useTripScans } from "../api/trips";
import { formatTime } from "../lib/dates";
import { can } from "../lib/perms";
import { useVocab } from "../lib/vocab";
import { InspectorKV, InspectorSection, SplitWorkspace, useInspector } from "../shell/inspector";
import { type OsmMarker, OsmSlippyMap } from "../shell/osm-map";
import { EmptyState, ErrorBanner, LoadingCards } from "../shell/ui";

const IST = "Asia/Kolkata";
const MAX_PILLS = 20;

const SCAN_WHY: Record<ScanList["why"], string> = {
  arrived: "Arrived with",
  camp: "Campus boarding",
  dep: "Leaving campus",
};

const SEV_RANK: Record<DashboardOpenAlert["severity"], number> = {
  critical: 0,
  high: 1,
  normal: 2,
};

function istParts(now = new Date()): { hour: number; minute: number; dateLabel: string } {
  const hour = Number(
    new Intl.DateTimeFormat("en-GB", { timeZone: IST, hour: "2-digit", hour12: false }).format(now),
  );
  const minute = Number(
    new Intl.DateTimeFormat("en-GB", { timeZone: IST, minute: "2-digit" }).format(now),
  );
  const weekday = new Intl.DateTimeFormat("en-IN", { timeZone: IST, weekday: "long" }).format(now);
  const day = new Intl.DateTimeFormat("en-IN", { timeZone: IST, day: "numeric" }).format(now);
  const month = new Intl.DateTimeFormat("en-IN", { timeZone: IST, month: "long" }).format(now);
  return { hour, minute, dateLabel: `${weekday} ${day} ${month}` };
}

function isCriticalAlert(a: DashboardOpenAlert): boolean {
  return a.severity === "critical" || a.kind === "not_on_bus" || a.kind === "left_on_bus";
}

function cleanAlertText(msg: string): string {
  return msg.replace(/\bno tap\b/gi, "not detected at stop");
}

type RiderCounts = {
  dropped: number;
  onBus: number;
  pending: number;
  absent: number;
  missing: number;
  total: number;
};

function tripRiders(t: DashboardActiveTrip): RiderCounts {
  const dropped = Math.max(0, t.alighted_count);
  const onBus = Math.max(0, t.boarded_count - t.alighted_count);
  const missing = Math.max(0, t.not_on_bus_count);
  const absent = Math.max(0, t.absent_count);
  const pending = Math.max(0, t.expected_riders - dropped - onBus - absent - missing);
  return { dropped, onBus, pending, absent, missing, total: dropped + onBus + pending + absent + missing };
}

/**
 * Scales rider categories to at most `MAX_PILLS` visual pills while guaranteeing every
 * non-zero category stays visible (e.g., 1 `not_on_bus` rider on a 50-seat bus keeps 1 red pill).
 */
function allocatePills(r: RiderCounts): { cls: string; key: string }[] {
  if (r.total === 0) return [];
  const cats: { key: string; cls: string; count: number }[] = [
    { key: "dropped", cls: "is-dropped", count: r.dropped },
    { key: "onbus", cls: "is-onbus", count: r.onBus },
    { key: "pending", cls: "is-pending", count: r.pending },
    { key: "absent", cls: "is-absent", count: r.absent },
    { key: "missing", cls: "is-missing", count: r.missing },
  ].filter((x) => x.count > 0);

  let counts: number[];
  if (r.total <= MAX_PILLS) {
    counts = cats.map((x) => x.count);
  } else {
    const raw = cats.map((x) => (x.count / r.total) * MAX_PILLS);
    counts = raw.map((v, i) => (cats[i] && cats[i].count > 0 ? Math.max(1, Math.floor(v)) : 0));
    let sum = counts.reduce((a, b) => a + b, 0);
    while (sum > MAX_PILLS) {
      let idx = 0;
      for (let i = 1; i < counts.length; i++) {
        if ((counts[i] ?? 0) > (counts[idx] ?? 0)) idx = i;
      }
      if ((counts[idx] ?? 0) <= 1) break;
      counts[idx] = (counts[idx] ?? 0) - 1;
      sum--;
    }
    const order = cats
      .map((_, i) => ({ i, frac: (raw[i] ?? 0) - Math.floor(raw[i] ?? 0) }))
      .sort((a, b) => b.frac - a.frac);
    let k = 0;
    while (sum < MAX_PILLS && order.length > 0) {
      const target = order[k % order.length];
      if (target) counts[target.i] = (counts[target.i] ?? 0) + 1;
      sum++;
      k++;
    }
  }

  const out: { cls: string; key: string }[] = [];
  cats.forEach((cat, ci) => {
    const n = counts[ci] ?? 0;
    for (let j = 0; j < n; j++) {
      out.push({ cls: cat.cls, key: `${cat.key}-${j}` });
    }
  });
  return out;
}

function tripSortRank(t: DashboardActiveTrip): number {
  if (t.status === "started") return 0;
  if (t.status === "completed") return t.empty_sweep_clear ? 2 : 1;
  return 3;
}

function selectActiveRun(
  trips: DashboardActiveTrip[],
  hour: number,
  minute: number,
): { direction: DashboardActiveTrip["direction"]; visible: DashboardActiveTrip[]; later: DashboardActiveTrip[] } {
  const nonCancelled = trips.filter((t) => t.status !== "cancelled");
  const isMorningTime = hour < 12 || (hour === 12 && minute < 30);
  const started = nonCancelled.filter((t) => t.status === "started");

  let direction: DashboardActiveTrip["direction"];
  let active: DashboardActiveTrip[];

  if (started.length > 0) {
    const hasTo = started.some((t) => t.direction === "to_school");
    const hasFrom = started.some((t) => t.direction === "from_school");
    direction =
      hasTo && hasFrom
        ? isMorningTime
          ? "to_school"
          : "from_school"
        : hasTo
          ? "to_school"
          : "from_school";
    active = nonCancelled.filter((t) => t.status === "started" || t.direction === direction);
  } else if (isMorningTime) {
    direction = "to_school";
    active = nonCancelled.filter((t) => t.direction === "to_school");
  } else {
    const fromTrips = nonCancelled.filter((t) => t.direction === "from_school");
    if (fromTrips.length > 0) {
      direction = "from_school";
      active = fromTrips;
    } else {
      const completed = nonCancelled.filter((t) => t.status === "completed");
      direction =
        completed.length > 0 && completed.every((t) => t.direction === "from_school")
          ? "from_school"
          : "to_school";
      active = completed;
    }
  }

  const visible = [...active].sort(
    (a, b) =>
      tripSortRank(a) - tripSortRank(b) ||
      a.planned_start.localeCompare(b.planned_start) ||
      a.bus_label.localeCompare(b.bus_label),
  );
  const visibleIds = new Set(visible.map((t) => t.trip_id));
  const later = nonCancelled.filter((t) => t.status === "scheduled" && !visibleIds.has(t.trip_id));
  return { direction, visible, later };
}

/** Mounted only for school-wide users (`user.campus_id == null`). */
function CampusScopeSelect(props: {
  value: number | undefined;
  onChange: (id: number | undefined) => void;
}) {
  const campuses = useCampuses();
  const list = (campuses.data ?? []).filter((x) => x.is_active);
  if (list.length <= 1) return null;
  return (
    <select
      className="sel"
      style={{ width: "auto", minWidth: 160 }}
      aria-label="Campus scope"
      value={props.value ?? ""}
      onChange={(e) => {
        const n = Number(e.target.value);
        props.onChange(Number.isInteger(n) && n > 0 ? n : undefined);
      }}
    >
      <option value="">All campuses</option>
      {list.map((cp) => (
        <option key={cp.id} value={cp.id}>
          {cp.name}
        </option>
      ))}
    </select>
  );
}

/**
 * `/dashboard`: ADR A44 v2.1 Operational Run View.
 * Calm porcelain / slate-navy hierarchy: `Needs action` strip, `Every student, every bus`
 * accountability centerpiece with honest Rev R route timelines and proportional rider pills,
 * plus bottom live map / `Later today` / `Due in 30 days` split.
 */
export function DashboardPage() {
  const me = useMe();
  const v = useVocab();
  const isSchoolWide = me.data != null && me.data.user?.campus_id == null;
  const [campusId, setCampusId] = useState<number | undefined>(undefined);

  const dash = useDashboard(campusId);
  const ack = useAckFromInbox();
  const c = dash.data;
  const perms = new Set(me.data?.permissions ?? []);
  const liveEnabled = Boolean(me.data?.features?.live_location);
  const canLive = can(perms, "live");
  const canTransport = can(perms, "transport");
  const readOnly = Boolean(me.data?.read_only);

  const inspector = useInspector(["overview", "scans"] as const);
  const inspectorOpen = inspector.inspectId != null;

  const { hour, minute, dateLabel } = istParts();
  const allTrips = c?.active_trips ?? [];
  const { direction: activeDirection, visible: visibleTrips, later: laterTrips } = useMemo(
    () => selectActiveRun(allTrips, hour, minute),
    [allTrips, hour, minute],
  );
  const isAfternoon = activeDirection === "from_school";

  const activeTotal = c ? c.trips.started + c.trips.scheduled + c.trips.completed : 0;
  const shiftTitle =
    c && activeTotal === 0
      ? "Today's runs"
      : isAfternoon
        ? "Afternoon run"
        : "Morning run";

  const busCount = useMemo(() => {
    const ids = new Set(visibleTrips.map((t) => t.vehicle_id));
    return ids.size > 0 ? ids.size : (c?.buses.active ?? 0);
  }, [visibleTrips, c?.buses.active]);

  const studentCount = c?.riders.expected_today ?? 0;
  const subtitle = c
    ? `${dateLabel}. ${studentCount} ${studentCount === 1 ? "student" : "students"} on ${busCount} ${busCount === 1 ? "bus" : "buses"}.`
    : `${dateLabel}.`;

  const topAlerts = useMemo(() => {
    const raw = [...(c?.open_alerts ?? [])];
    raw.sort((a, b) => {
      const ca = isCriticalAlert(a) ? 0 : 1;
      const cb = isCriticalAlert(b) ? 0 : 1;
      if (ca !== cb) return ca - cb;
      const sa = SEV_RANK[a.severity] ?? 9;
      const sb = SEV_RANK[b.severity] ?? 9;
      if (sa !== sb) return sa - sb;
      return Date.parse(b.at) - Date.parse(a.at);
    });
    return raw.slice(0, 3);
  }, [c?.open_alerts]);

  const totals = useMemo(() => {
    return visibleTrips.reduce<RiderCounts>(
      (acc, t) => {
        const r = tripRiders(t);
        return {
          dropped: acc.dropped + r.dropped,
          onBus: acc.onBus + r.onBus,
          pending: acc.pending + r.pending,
          absent: acc.absent + r.absent,
          missing: acc.missing + r.missing,
          total: acc.total + r.total,
        };
      },
      { dropped: 0, onBus: 0, pending: 0, absent: 0, missing: 0, total: 0 },
    );
  }, [visibleTrips]);

  const inspectedTrip =
    inspector.inspectId != null
      ? (allTrips.find((t) => t.trip_id === inspector.inspectId) ?? null)
      : null;

  const mainContent = c ? (
    <>
      {/* 1. Needs action strip */}
      <section className="card mb16" aria-label="Needs action">
        <div className="dash-section-head">
          <div className="row" style={{ gap: 8 }}>
            <h2 className="dash-section-title">Needs action</h2>
            {c.alerts.open > 0 && <span className="bd bd-red num">{c.alerts.open}</span>}
          </div>
          <Link className="link fs13" to="/alerts">
            {c.alerts.open > 0 ? `All ${c.alerts.open} open alerts` : "All alerts"}
          </Link>
        </div>
        {ack.error && (
          <div style={{ padding: "12px 18px 0" }}>
            <ErrorBanner message={ack.error.message} />
          </div>
        )}
        {topAlerts.length === 0 ? (
          <div className="card-b fs13 mut">All clear. No open alerts right now.</div>
        ) : (
          <div className="needs-action-list">
            {topAlerts.map((a) => {
              const critical = isCriticalAlert(a);
              const highlightRow = critical;
              const busy = ack.isPending && ack.variables === a.id;
              const meta = [
                a.vehicle_label,
                a.route_code,
                formatTime(a.at),
                a.status === "acknowledged" ? "Acknowledged" : null,
              ]
                .filter(Boolean)
                .join(" · ");
              return (
                <div
                  key={a.id}
                  className={highlightRow ? "needs-action-row is-critical" : "needs-action-row"}
                >
                  <span
                    className={
                      critical
                        ? "needs-action-icon is-critical"
                        : "needs-action-icon is-warn"
                    }
                    aria-hidden="true"
                  >
                    <AlertTriangle size={16} />
                  </span>
                  <div className="needs-action-body">
                    <div className="needs-action-msg">{cleanAlertText(a.message)}</div>
                    <div className="needs-action-meta">{meta}</div>
                  </div>
                  <div className="needs-action-actions">
                    {a.trip_id != null ? (
                      <button
                        type="button"
                        className={highlightRow ? "btn btn-danger" : "btn btn-outline"}
                        onClick={() => inspector.openInspector(a.trip_id as number)}
                      >
                        Inspect trip
                      </button>
                    ) : (
                      <Link
                        className={highlightRow ? "btn btn-danger" : "btn btn-outline"}
                        to="/alerts"
                      >
                        Review alert
                      </Link>
                    )}
                    {canLive && !readOnly && a.status === "open" && (
                      <button
                        type="button"
                        className="btn btn-outline"
                        disabled={busy}
                        onClick={() => ack.mutate(a.id)}
                      >
                        {busy ? "Saving…" : "Acknowledge"}
                      </button>
                    )}
                  </div>
                </div>
              );
            })}
          </div>
        )}
      </section>

      {/* 2. Every student, every bus centerpiece */}
      <section className="card mb16" aria-label="Every student, every bus">
        <div className="dash-section-head" style={{ gap: "10px 18px" }}>
          <h2 className="dash-section-title">Every student, every bus</h2>
          <div className="fleet-legend">
            <span className="fleet-legend-item">
              <span className="fleet-swatch is-dropped" aria-hidden="true" />
              <span>
                <strong className="num">{totals.dropped}</strong>{" "}
                {isAfternoon ? "dropped" : `at ${v.destLower}`}
              </span>
            </span>
            <span className="fleet-legend-item">
              <span className="fleet-swatch is-onbus" aria-hidden="true" />
              <span>
                <strong className="num">{totals.onBus}</strong> on bus
              </span>
            </span>
            <span className="fleet-legend-item">
              <span className="fleet-swatch is-pending" aria-hidden="true" />
              <span>
                <strong className="num">{totals.pending}</strong> yet to board
              </span>
            </span>
            <span className="fleet-legend-item">
              <span className="fleet-swatch is-absent" aria-hidden="true" />
              <span>
                <strong className="num">{totals.absent}</strong> absent
              </span>
            </span>
            <span className="fleet-legend-item">
              <span className="fleet-swatch is-missing" aria-hidden="true" />
              <span>
                <strong className="num">{totals.missing}</strong> not on bus
              </span>
            </span>
          </div>
        </div>

        {visibleTrips.length === 0 ? (
          <EmptyState
            icon={<RouteIcon size={20} />}
            title="No runs scheduled today"
            description={`Regular routes schedule automatically on ${v.destLower} days at 00:30 IST.`}
          />
        ) : (
          <div className="tbl-wrap">
            <table className="tbl">
              <thead>
                <tr>
                  <th>Bus</th>
                  <th>Route</th>
                  <th>Students</th>
                  <th>Status</th>
                  <th style={{ textAlign: "right" }}>
                    {isAfternoon ? "Dropped" : `At ${v.destLower}`}
                  </th>
                </tr>
              </thead>
              <tbody>
                {visibleTrips.map((t) => {
                  const selected = inspector.inspectId === t.trip_id;
                  const r = tripRiders(t);
                  return (
                    <tr
                      key={t.trip_id}
                      className={selected ? "tr-selectable tr-selected" : "tr-selectable"}
                      onClick={() => inspector.openInspector(t.trip_id)}
                    >
                      <td className="nowrap">
                        <button
                          type="button"
                          className="fleet-bus-btn"
                          onClick={(e) => {
                            e.stopPropagation();
                            inspector.openInspector(t.trip_id);
                          }}
                        >
                          <span className="fleet-bus-name">{t.bus_label}</span>
                          <span className="fleet-bus-reg">{t.bus_reg_no}</span>
                        </button>
                      </td>
                      <td>
                        <RouteTimelineCell trip={t} destLower={v.destLower} />
                      </td>
                      <td>
                        <StudentPillCell riders={r} trip={t} destLower={v.destLower} />
                      </td>
                      <td className="nowrap">
                        <TripStatusBadge trip={t} destLower={v.destLower} />
                      </td>
                      <td className="nowrap num" style={{ textAlign: "right" }}>
                        <ArrivalCell trip={t} />
                      </td>
                    </tr>
                  );
                })}
              </tbody>
            </table>
          </div>
        )}
      </section>

      {/* 3. Bottom 2-column split */}
      <div className="dash-bottom-split">
        <section className="card" aria-label="Live fleet">
          <div className="dash-section-head">
            <div className="row" style={{ gap: 8 }}>
              <h2 className="dash-section-title">Live fleet</h2>
              <span className="mut fs12 num">
                {c.buses.online} of {c.buses.active} online
              </span>
            </div>
            {canLive && liveEnabled && (
              <Link className="btn btn-outline btn-sm" to="/live">
                Open live map
              </Link>
            )}
          </div>
          {liveEnabled && canLive ? (
            <div className="card-b">
              <DockedFleetMap
                focusVehicleId={inspectedTrip?.vehicle_id ?? null}
                onSelectTrip={(tripId) => inspector.openInspector(tripId)}
              />
            </div>
          ) : (
            <div className="card-b">
              <div className="row" style={{ gap: 10, alignItems: "flex-start" }}>
                <span
                  className="needs-action-icon is-warn"
                  style={{ background: "var(--surface-2)", color: "var(--ink-2)" }}
                  aria-hidden="true"
                >
                  <Radio size={16} />
                </span>
                <div style={{ minWidth: 0, flex: 1 }}>
                  <div className="sb6 fs14">Live GPS is not enabled yet</div>
                  <p className="mut fs13 mt4">
                    Boarding events are recorded by the on-bus UHF reader. Map pins turn on once
                    bus tracker feeds are connected.
                  </p>
                  <div className="row fs13 mt12 num" style={{ gap: "6px 16px", flexWrap: "wrap" }}>
                    <span>
                      <strong>{c.buses.online}</strong>/{c.buses.active} units online
                    </span>
                    <span>
                      <strong>{c.sweeps.empty_scans_clear}</strong> empty-bus sweeps clear
                    </span>
                    <span className={c.sweeps.units_antenna_warn > 0 ? "c-orange b" : undefined}>
                      <strong>{c.sweeps.units_antenna_warn}</strong> antenna warnings
                    </span>
                  </div>
                  <div className="row mt12" style={{ gap: 8, flexWrap: "wrap" }}>
                    <Link className="btn btn-outline btn-sm" to="/trips">
                      View trips
                    </Link>
                    {canTransport && (
                      <Link className="btn btn-outline btn-sm" to="/fleet">
                        Manage fleet
                      </Link>
                    )}
                  </div>
                </div>
              </div>
            </div>
          )}
        </section>

        <div className="dash-side-stack">
          <section className="card" aria-label="Later today">
            <div className="dash-section-head">
              <h2 className="dash-section-title">Later today</h2>
              <div className="row" style={{ gap: 10 }}>
                {laterTrips.length > 6 && (
                  <span className="mut fs12 num">Showing 6 of {laterTrips.length}</span>
                )}
                <Link className="link fs13" to="/trips">
                  {laterTrips.length > 0 ? `All ${laterTrips.length} scheduled` : "All trips"}
                </Link>
              </div>
            </div>
            {laterTrips.length === 0 ? (
              <div className="card-b mut fs13">No later trips scheduled today.</div>
            ) : (
              <div>
                {laterTrips.slice(0, 6).map((t) => (
                  <div key={t.trip_id} className="later-row">
                    <div className="later-time">{t.planned_start}</div>
                    <div className="later-body">
                      <div className="later-title">
                        {t.bus_label} · {t.direction === "to_school" ? v.toDest : v.fromDest}
                      </div>
                      <div className="later-sub">
                        {t.route_code} · {t.route_name}
                      </div>
                    </div>
                    <button
                      type="button"
                      className="btn btn-outline btn-sm"
                      onClick={() => inspector.openInspector(t.trip_id)}
                    >
                      View
                    </button>
                  </div>
                ))}
              </div>
            )}
          </section>

          <section className="card" aria-label="Due in 30 days">
            <div className="dash-section-head">
              <h2 className="dash-section-title">Due in 30 days</h2>
              <ShieldCheck size={16} color="var(--muted)" aria-hidden="true" />
            </div>
            <div>
              <div className="due-row">
                <div>
                  <div className="later-title num">
                    {c.compliance.vehicle_docs_expiring_30d} bus{" "}
                    {c.compliance.vehicle_docs_expiring_30d === 1 ? "document" : "documents"}
                  </div>
                  <div className="later-sub">Fitness, insurance, permit or PUC</div>
                </div>
                {canTransport ? (
                  <Link className="btn btn-outline btn-sm" to="/fleet">
                    View bus
                  </Link>
                ) : (
                  <span className="mut fs12">—</span>
                )}
              </div>
              <div className="due-row">
                <div>
                  <div className="later-title num">
                    {c.compliance.crew_licences_expiring_30d} crew{" "}
                    {c.compliance.crew_licences_expiring_30d === 1 ? "licence" : "licences"}
                  </div>
                  <div className="later-sub">Driver driving licences due for renewal</div>
                </div>
                {canTransport ? (
                  <Link className="btn btn-outline btn-sm" to="/fleet/crew">
                    View crew
                  </Link>
                ) : (
                  <span className="mut fs12">—</span>
                )}
              </div>
            </div>
          </section>
        </div>
      </div>
    </>
  ) : null;

  return (
    <>
      <div className="dash-head">
        <div>
          <h1 className="dash-title">{shiftTitle}</h1>
          <p className="dash-sub">{subtitle}</p>
        </div>
        <div className="dash-meta-row">
          {dash.dataUpdatedAt > 0 && (
            <span className="dash-live-pill">
              <span className="dotc dotc-green live-pulse" aria-hidden="true" />
              <span>Updated {formatTime(new Date(dash.dataUpdatedAt).toISOString())}</span>
            </span>
          )}
          {isSchoolWide && <CampusScopeSelect value={campusId} onChange={setCampusId} />}
          <button
            className="btn btn-outline"
            type="button"
            disabled={dash.isFetching}
            onClick={() => dash.refetch()}
          >
            <RefreshCw
              size={15}
              className={dash.isFetching ? "sf-spin" : undefined}
              aria-hidden="true"
            />
            Refresh
          </button>
        </div>
      </div>

      {dash.error && <ErrorBanner message={dash.error.message} />}
      {dash.isPending && !c && <LoadingCards count={3} />}

      {c && (
        <SplitWorkspace
          open={inspectorOpen}
          onClose={inspector.closeInspector}
          ariaLabel="Trip inspector"
          title={
            inspectedTrip
              ? `${inspectedTrip.route_code} · ${inspectedTrip.route_name}`
              : inspector.inspectId != null
                ? `Trip #${inspector.inspectId}`
                : undefined
          }
          subtitle={
            inspectedTrip
              ? `${inspectedTrip.bus_label} · ${inspectedTrip.planned_start} IST`
              : undefined
          }
          badge={
            inspectedTrip ? (
              <TripStatusBadge trip={inspectedTrip} destLower={v.destLower} />
            ) : undefined
          }
          headerActions={
            inspector.inspectId != null ? (
              <Link className="btn btn-outline btn-sm" to={`/trips?inspect=${inspector.inspectId}`}>
                Open trip
              </Link>
            ) : undefined
          }
          tabs={[
            { key: "overview", label: "Overview" },
            { key: "scans", label: "Scans" },
          ]}
          activeTab={inspector.activeTab}
          onTabChange={inspector.setTab}
          inspector={
            inspector.inspectId != null ? (
              <TripInspectorBody
                tripId={inspector.inspectId}
                trip={inspectedTrip}
                activeTab={inspector.activeTab}
                canLive={canLive && liveEnabled}
              />
            ) : null
          }
        >
          {mainContent}
        </SplitWorkspace>
      )}
    </>
  );
}

function RouteTimelineCell({ trip: t, destLower }: { trip: DashboardActiveTrip; destLower: string }) {
  const isCompleted = t.status === "completed";
  const isScheduled = t.status === "scheduled";
  const isOffline = !t.unit_online && !isCompleted && !isScheduled;
  const hasStopProgress = t.stops_total > 0 && t.stops_done > 0;

  let pct = 8;
  let caption = `${t.route_code}, scheduled ${t.planned_start}`;
  if (isCompleted) {
    pct = 96;
    caption =
      t.direction === "to_school"
        ? `${t.route_code}, reached ${destLower}`
        : `${t.route_code}, completed`;
  } else if (isOffline) {
    pct = hasStopProgress ? Math.min(88, Math.max(12, Math.round((t.stops_done / t.stops_total) * 100))) : 16;
    caption = t.unit_uid ? `${t.route_code}, unit offline` : `${t.route_code}, no unit installed`;
  } else if (!isScheduled) {
    if (hasStopProgress) {
      pct = Math.min(90, Math.max(12, Math.round((t.stops_done / t.stops_total) * 100)));
      caption =
        t.next_stop_seq != null && t.next_stop_seq > 0
          ? `${t.route_code}, stop ${t.next_stop_seq} of ${t.stops_total} next`
          : `${t.route_code}, ${t.stops_done} of ${t.stops_total} stops`;
    } else {
      pct = 18;
      caption = `${t.route_code}, running`;
    }
  }

  const dotCount = Math.min(t.stops_total, 6);
  const dotPositions =
    hasStopProgress && dotCount >= 2
      ? Array.from({ length: dotCount }, (_, i) => Math.round((i / (dotCount - 1)) * 100))
      : [0, 100];

  return (
    <div className="route-cell">
      <div className="route-track" aria-hidden="true">
        <span
          className={
            isCompleted ? "route-line is-done" : isOffline ? "route-line is-offline" : "route-line"
          }
        />
        {!isCompleted && !isOffline && !isScheduled && (
          <span className="route-line-fill" style={{ width: `calc(${pct}% - 4px)` }} />
        )}
        {dotPositions.map((dp, idx) => {
          const done = isCompleted || (hasStopProgress && dp <= pct);
          return (
            <span
              // biome-ignore lint/suspicious/noArrayIndexKey: visual stop ticks ordered left-to-right
              key={idx}
              className={done ? "route-dot is-done" : "route-dot"}
              style={{ left: dp === 0 ? 4 : dp === 100 ? "calc(100% - 4px)" : `${dp}%` }}
            />
          );
        })}
        {!isCompleted && (
          <span className="route-bus-pin" style={{ left: `${pct}%` }}>
            <BusFront size={10} strokeWidth={2.5} />
          </span>
        )}
      </div>
      <span className="route-caption">{caption}</span>
    </div>
  );
}

function StudentPillCell({
  riders: r,
  trip: t,
  destLower,
}: {
  riders: RiderCounts;
  trip: DashboardActiveTrip;
  destLower: string;
}) {
  const pills = allocatePills(r);
  const alightLabel = t.direction === "from_school" ? "dropped" : `at ${destLower}`;
  const label = `${r.dropped} ${alightLabel}, ${r.onBus} on bus, ${r.pending} yet to board, ${r.absent} absent, ${r.missing} not on bus`;
  const summaryParts: string[] = [];
  if (t.status === "completed") {
    summaryParts.push(`${r.dropped}/${t.expected_riders} ${alightLabel}`);
  } else if (t.expected_riders > 0) {
    summaryParts.push(`${t.boarded_count}/${t.expected_riders} read`);
  } else {
    summaryParts.push("No roster assigned");
  }
  if (r.missing > 0) summaryParts.push(`${r.missing} not on bus`);

  return (
    <div>
      {pills.length > 0 ? (
        <div className="pill-strip" role="img" aria-label={label} title={label}>
          {pills.map((p) => (
            <span key={p.key} className={`rpill ${p.cls}`} />
          ))}
        </div>
      ) : (
        <span className="mut fs12">—</span>
      )}
      <div className="pill-caption">{summaryParts.join(" · ")}</div>
    </div>
  );
}

function TripStatusBadge({
  trip: t,
  destLower,
}: {
  trip: DashboardActiveTrip;
  destLower: string;
}) {
  if (t.status === "cancelled") return <span className="bd bd-red">Cancelled</span>;
  if (t.status === "completed") {
    if (!t.empty_sweep_clear) return <span className="bd bd-yellow">Sweep pending</span>;
    return (
      <span className="bd bd-green">
        {t.direction === "to_school" ? `At ${destLower}` : "Sweep clear"}
      </span>
    );
  }
  if (t.status === "scheduled") return <span className="bd bd-gray">Scheduled</span>;
  if (!t.unit_online) {
    return <span className="bd bd-yellow">{t.unit_uid ? "Unit offline" : "No unit"}</span>;
  }
  return <span className="bd bd-blue">Running</span>;
}

function ArrivalCell({ trip: t }: { trip: DashboardActiveTrip }) {
  if (t.status === "completed" && t.ended_at) {
    return <span className="sb6">{formatTime(t.ended_at)}</span>;
  }
  if (t.eta_next_at) {
    return (
      <span>
        <span className="sb6">{formatTime(t.eta_next_at)}</span>{" "}
        <span className="mut fs12">expected</span>
      </span>
    );
  }
  if (t.status === "scheduled") {
    return <span className="mut">{t.planned_start}</span>;
  }
  if (!t.unit_online) {
    return <span className="mut">Not known</span>;
  }
  return <span className="mut">—</span>;
}

function TripInspectorBody(props: {
  tripId: number;
  trip: DashboardActiveTrip | null;
  activeTab: "overview" | "scans";
  canLive: boolean;
}) {
  const v = useVocab();
  const scansQ = useTripScans(props.tripId, props.activeTab === "scans");
  const t = props.trip;

  if (props.activeTab === "scans") {
    if (scansQ.isPending) {
      return (
        <InspectorSection title="Cabin scans">
          <p className="mut fs12">Loading cabin scans…</p>
        </InspectorSection>
      );
    }
    if (scansQ.error) {
      return (
        <InspectorSection title="Cabin scans">
          <ErrorBanner message={scansQ.error.message} />
        </InspectorSection>
      );
    }
    const scans = [
      ...(scansQ.data.departure ?? []),
      ...(scansQ.data.arrived ? [scansQ.data.arrived] : []),
    ];
    const route = scansQ.data.route_students ?? [];
    const notBoarded = scansQ.data.not_boarded ?? [];
    if (scans.length === 0 && notBoarded.length === 0) {
      return (
        <InspectorSection title="Cabin scans">
          <p className="mut fs13">
            {t && !t.unit_uid
              ? "No boarding unit is installed on this bus."
              : "No cabin scans kept for this trip yet."}
          </p>
        </InspectorSection>
      );
    }
    return (
      <>
        {scans.map((s) => {
          const found = s.students ?? [];
          const read = new Set(found.map((x) => x.id));
          const missing = route.filter((x) => !read.has(x.id));
          return (
            <InspectorSection
              key={`${s.why}-${s.at}`}
              title={SCAN_WHY[s.why]}
              action={
                <span className="mut fs12 num">
                  {formatTime(s.at)} · {found.length} read
                  {s.unknown_cards > 0 ? ` · ${s.unknown_cards} unknown` : ""}
                  {!s.known ? " · partial" : ""}
                </span>
              }
            >
              <div className="fs13">
                {found.map((x) => x.name + (x.on_route ? "" : " (other route)")).join(", ") || "—"}
              </div>
              {s.known && missing.length > 0 && (
                <div className="fs12 mut mt8">
                  Not read on bus: {missing.map((x) => x.name).join(", ")}
                </div>
              )}
            </InspectorSection>
          );
        })}
        {notBoarded.length > 0 && (
          <InspectorSection title="Not on the bus">
            <div style={{ display: "grid", gap: 6 }}>
              {notBoarded.map((nb) => (
                <div
                  key={`${nb.student_id}-${nb.at}`}
                  className="row fs13"
                  style={{ gap: 8, flexWrap: "wrap" }}
                >
                  <span>{nb.student_name}</span>
                  <span className="mut fs12 num">{formatTime(nb.at)}</span>
                  {nb.cleared_at && (
                    <span className="bd bd-green">
                      Found on {nb.cleared_bus_label ?? "another bus"} · {formatTime(nb.cleared_at)}
                    </span>
                  )}
                </div>
              ))}
            </div>
          </InspectorSection>
        )}
      </>
    );
  }

  if (!t) {
    return (
      <InspectorSection title="Trip details">
        <p className="mut fs13">
          This trip is not in today's active list (it may belong to an earlier day or another campus
          filter).
        </p>
        <div className="mt12">
          <Link className="btn btn-outline btn-sm" to={`/trips?inspect=${props.tripId}`}>
            Open on Trips page
          </Link>
        </div>
      </InspectorSection>
    );
  }

  const dir = t.direction === "to_school" ? v.toDest : v.fromDest;
  return (
    <>
      <InspectorSection title="Trip summary">
        <InspectorKV
          items={[
            { label: "Direction", value: dir },
            { label: "Planned start", value: `${t.planned_start} IST`, mono: true },
            {
              label: "Started",
              value: t.started_at
                ? `${formatTime(t.started_at)}${t.started_by ? ` (${t.started_by.replace("_", " ")})` : ""}`
                : "Not started",
              mono: Boolean(t.started_at),
            },
            {
              label: "Ended",
              value: t.ended_at ? formatTime(t.ended_at) : "—",
              mono: Boolean(t.ended_at),
            },
            {
              label: "Last event",
              value: t.last_event_at ? formatTime(t.last_event_at) : "—",
              mono: Boolean(t.last_event_at),
            },
            {
              label: "Empty-bus sweep",
              value: t.empty_sweep_clear ? "Clear" : "Pending",
            },
          ]}
        />
      </InspectorSection>

      <InspectorSection title="Riders">
        <InspectorKV
          items={[
            { label: "Expected", value: t.expected_riders, mono: true },
            { label: "Read on bus", value: t.boarded_count, mono: true },
            { label: "Dropped", value: t.alighted_count, mono: true },
            { label: "Declared absent", value: t.absent_count, mono: true },
          ]}
        />
      </InspectorSection>

      <InspectorSection title="Vehicle & unit">
        <InspectorKV
          items={[
            { label: "Bus", value: `${t.bus_label} (${t.bus_reg_no})`, mono: true },
            { label: "Unit UID", value: t.unit_uid ?? "None installed", mono: true },
            { label: "Unit link", value: t.unit_online ? "Online" : "Offline" },
          ]}
        />
        <div className="row mt12" style={{ gap: 8, flexWrap: "wrap" }}>
          <Link className="btn btn-outline btn-sm" to={`/trips?inspect=${t.trip_id}`}>
            Manage on Trips
          </Link>
          {props.canLive && (
            <Link className="btn btn-outline btn-sm" to={`/live?inspect=${t.vehicle_id}`}>
              View on Live
            </Link>
          )}
        </div>
      </InspectorSection>
    </>
  );
}

/**
 * Rendered ONLY when `features.live_location` is enabled and the user has `live` permission.
 * Uses Google Maps when `maps_key` is configured, or free zero-key OpenStreetMap tiles otherwise.
 */
function DockedFleetMap(props: {
  focusVehicleId: number | null;
  onSelectTrip?: (tripId: number) => void;
}) {
  const board = useLiveBoard();
  const buses = board.data?.items ?? [];
  const mapsKey = board.data?.maps_key;
  const withFix = buses.filter((b) => b.position != null);
  if (board.isPending && !board.data) {
    return <p className="mut fs13">Loading live positions…</p>;
  }
  if (!board.data || withFix.length === 0) {
    return <p className="mut fs13">No buses have sent a live GPS fix yet today.</p>;
  }
  if (mapsKey) {
    return <DockedMapCanvas mapsKey={mapsKey} buses={buses} focus={props.focusVehicleId} />;
  }
  const markers: OsmMarker[] = withFix.map((b) => ({
    id: b.bus.id,
    lat: b.position?.lat ?? 0,
    lon: b.position?.lon ?? 0,
    label: b.trip ? `${b.bus.label} · ${b.trip.route.code}` : b.bus.label,
    title: `${b.bus.label} (${b.bus.reg_no})`,
    tone: b.online ? (b.trip ? "green" : "blue") : "muted",
    heading: b.position?.heading,
    kind: "bus",
    selected: props.focusVehicleId === b.bus.id,
  }));
  const focused =
    props.focusVehicleId != null
      ? withFix.find((b) => b.bus.id === props.focusVehicleId)?.position
      : null;
  return (
    <OsmSlippyMap
      className="card"
      height="clamp(250px, 34vh, 330px)"
      ariaLabel="Live fleet map"
      markers={markers}
      focusKey={props.focusVehicleId}
      focusPoint={focused ? { lat: focused.lat, lon: focused.lon } : null}
      onSelectMarker={(id) => {
        const match = withFix.find((b) => b.bus.id === Number(id));
        if (match?.trip && props.onSelectTrip) props.onSelectTrip(match.trip.id);
      }}
    />
  );
}

function DockedMapCanvas(props: { mapsKey: string; buses: BoardBus[]; focus: number | null }) {
  const el = useRef<HTMLDivElement>(null);
  const map = useRef<google.maps.Map | null>(null);
  const markers = useRef(new Map<number, google.maps.Marker>());
  const fitted = useRef(false);
  const [ready, setReady] = useState(false);
  const [failed, setFailed] = useState(false);
  const keyRef = useRef(props.mapsKey);

  useEffect(() => {
    let cancelled = false;
    import("../lib/maps")
      .then(({ loadMaps }) => loadMaps(keyRef.current))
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
      .catch(() => !cancelled && setFailed(true));
    return () => {
      cancelled = true;
    };
  }, []);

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
        fillColor: b.online ? (b.trip ? "#15803d" : "#2446c8") : "#64748b",
        fillOpacity: 1,
        strokeColor: "#fff",
        strokeWeight: 1.5,
      };
      const title = `${b.bus.label}${b.trip ? ` · ${b.trip.route.code}` : ""}`;
      const existing = markers.current.get(b.bus.id);
      if (existing) {
        existing.setPosition(at);
        existing.setIcon(icon);
        existing.setTitle(title);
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
      map.current.fitBounds(bounds, 40);
      if ((map.current.getZoom() ?? 0) > 15) map.current.setZoom(15);
      fitted.current = true;
    }
  }, [ready, props.buses]);

  useEffect(() => {
    if (!ready || !map.current || props.focus == null) return;
    const pos = markers.current.get(props.focus)?.getPosition();
    if (pos) {
      map.current.panTo(pos);
      map.current.setZoom(15);
    }
  }, [ready, props.focus]);

  if (failed) return null;
  return (
    <div
      ref={el}
      style={{ height: 280, borderRadius: 10, overflow: "hidden" }}
      role="application"
      aria-label="Live fleet map"
    />
  );
}
