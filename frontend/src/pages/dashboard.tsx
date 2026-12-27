import {
  AlertTriangle,
  BarChart3,
  Bell,
  Bus,
  Map as MapIcon,
  Megaphone,
  Navigation,
  Radio,
  RefreshCw,
  Route as RouteIcon,
  ShieldCheck,
  UsersRound,
} from "lucide-react";
import { type ReactNode, useEffect, useRef, useState } from "react";
import { Link, useNavigate } from "react-router";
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
import { ActivityBars, DonutRing } from "../shell/charts";
import { InspectorKV, InspectorSection, SplitWorkspace, useInspector } from "../shell/inspector";
import { type OsmMarker, OsmSlippyMap } from "../shell/osm-map";
import { EmptyState, ErrorBanner, LoadingCards, PageHeader, TableWrap } from "../shell/ui";

type KpiDot = "red" | "amber" | "live";
type TripFilter = "all" | "started" | "scheduled" | "completed" | "unboarded" | "offline";

const TRIP_BADGE: Record<DashboardActiveTrip["status"], [string, string]> = {
  scheduled: ["Scheduled", "bd bd-blue"],
  started: ["Running", "bd bd-green"],
  completed: ["Done", "bd bd-gray"],
  cancelled: ["Cancelled", "bd bd-red"],
};

const SCAN_WHY: Record<ScanList["why"], string> = {
  arrived: "Arrived with",
  camp: "Campus boarding",
  dep: "Leaving campus",
};

const QUICK_LINKS = [
  { to: "/live", label: "Live fleet", icon: Radio, perms: ["live"] },
  { to: "/alerts", label: "Alerts inbox", icon: Bell, perms: ["live"] },
  { to: "/trips", label: "Trips", icon: RouteIcon, perms: ["transport", "live"] },
  { to: "/announcements", label: "Announcements", icon: Megaphone, perms: ["live"] },
  { to: "/routes", label: "Routes & stops", icon: MapIcon, perms: ["transport"] },
  { to: "/students", label: "Students", icon: UsersRound },
  { to: "/fleet", label: "Vehicles & crew", icon: Bus, perms: ["transport"] },
  { to: "/reports", label: "Reports", icon: BarChart3, perms: ["reports"] },
] as const;

function KpiButton(props: {
  icon: ReactNode;
  value: number | string;
  label: string;
  foot?: ReactNode;
  active?: boolean;
  dot?: KpiDot;
  onClick: () => void;
}) {
  return (
    <button
      type="button"
      className={props.active ? "kpi clk is-active" : "kpi clk"}
      aria-pressed={props.active}
      onClick={props.onClick}
    >
      <div className="kpi-top">
        <div className="kpi-label-wrap">
          {props.dot && (
            <span
              className={
                props.dot === "live"
                  ? "dotc live-pulse"
                  : props.dot === "red"
                    ? "dotc dotc-red"
                    : "dotc dotc-amber"
              }
              aria-hidden="true"
            />
          )}
          <span className="kpi-l">{props.label}</span>
        </div>
        <div className="kpi-ic" aria-hidden="true">
          {props.icon}
        </div>
      </div>
      <div className="kpi-v num">{props.value}</div>
      <div className="kpi-f num">{props.foot}</div>
    </button>
  );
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
 * `/dashboard`: Interactive Operations Command Center (M8R.35, ADR A41).
 * 4-up clickable KPI filters, pure-SVG trip & rider donuts + 30-min IST activity bars,
 * Rev R empty-bus sweep / 4-antenna / 30-day compliance strip, docked live map when
 * server-enabled with a Maps key, active trips Master-Detail inspector, and 1-click alert triage.
 */
export function DashboardPage() {
  const me = useMe();
  const nav = useNavigate();
  const v = useVocab();
  const isSchoolWide = me.data != null && me.data.user?.campus_id == null;
  const [campusId, setCampusId] = useState<number | undefined>(undefined);
  const [filter, setFilter] = useState<TripFilter>("all");

  const dash = useDashboard(campusId);
  const c = dash.data;
  const perms = new Set(me.data?.permissions ?? []);
  const liveEnabled = Boolean(me.data?.features?.live_location);
  const canLive = can(perms, "live");
  const canTransport = can(perms, "transport");
  const readOnly = Boolean(me.data?.read_only);
  const links = QUICK_LINKS.filter((l) => !("perms" in l) || l.perms.some((p) => can(perms, p)));

  const inspector = useInspector(["overview", "scans"] as const);
  const inspectorOpen = inspector.inspectId != null;

  const allTrips = c?.active_trips ?? [];
  const filteredTrips = allTrips.filter((t) => {
    if (filter === "all") return true;
    if (filter === "unboarded") {
      return (
        (t.status === "started" || t.status === "completed") &&
        t.expected_riders > t.boarded_count + t.absent_count
      );
    }
    if (filter === "offline") return !t.unit_online;
    return t.status === filter;
  });

  const inspectedTrip =
    inspector.inspectId != null
      ? (allTrips.find((t) => t.trip_id === inspector.inspectId) ?? null)
      : null;

  const openAlerts = c?.open_alerts ?? [];
  const totalTrips = c
    ? c.trips.started + c.trips.scheduled + c.trips.completed + c.trips.cancelled
    : 0;
  const activeCount = c ? c.trips.started + c.trips.scheduled + c.trips.completed : 0;
  const complianceTotal = c
    ? c.compliance.vehicle_docs_expiring_30d + c.compliance.crew_licences_expiring_30d
    : 0;

  const toggleFilter = (next: TripFilter) => {
    setFilter((cur) => (cur === next ? "all" : next));
  };

  const tripsBoardCard = c ? (
    <section className="card">
      <div className="card-h" style={{ flexWrap: "wrap", gap: 8 }}>
        <div className="row" style={{ gap: 8, flexWrap: "wrap" }}>
          <span className="card-t">Today's active trips</span>
          <span className="mut fs12 num">
            {filteredTrips.length} of {allTrips.length}
          </span>
        </div>
        <div className="status-pills" style={{ margin: 0 }} role="group" aria-label="Filter trips">
          {(
            [
              ["all", "All"],
              ["started", "Running"],
              ["scheduled", "Scheduled"],
              ["completed", "Done"],
            ] as const
          ).map(([key, label]) => (
            <button
              key={key}
              type="button"
              className={filter === key ? "btn btn-sm btn-soft" : "btn btn-sm btn-outline"}
              aria-pressed={filter === key}
              onClick={() => setFilter(key)}
            >
              {label}
            </button>
          ))}
          {(filter === "unboarded" || filter === "offline") && (
            <button
              type="button"
              className="btn btn-sm btn-soft"
              aria-pressed="true"
              onClick={() => setFilter("all")}
            >
              {filter === "unboarded" ? "Unboarded riders" : "Unit offline"} ×
            </button>
          )}
        </div>
      </div>
      {filteredTrips.length === 0 ? (
        <EmptyState
          icon={<RouteIcon size={20} />}
          title={allTrips.length === 0 ? "No trips scheduled today" : "No matching trips"}
          description={
            allTrips.length === 0
              ? `Regular routes schedule automatically on ${v.destLower} days at 00:30.`
              : "Clear the active filter to view all trips."
          }
          action={
            filter !== "all" ? (
              <button
                type="button"
                className="btn btn-outline btn-sm"
                onClick={() => setFilter("all")}
              >
                Show all trips
              </button>
            ) : undefined
          }
        />
      ) : (
        <TableWrap>
          <table className="tbl">
            <thead>
              <tr>
                <th>Start</th>
                <th>Route</th>
                <th>Bus & unit</th>
                <th>Riders</th>
                <th>Status</th>
              </tr>
            </thead>
            <tbody>
              {filteredTrips.map((t) => {
                const selected = inspector.inspectId === t.trip_id;
                const [statusLabel, statusCls] = TRIP_BADGE[t.status];
                const dir =
                  t.direction === "to_school" ? v.toDest.toLowerCase() : v.fromDest.toLowerCase();
                return (
                  <tr
                    key={t.trip_id}
                    className={selected ? "tr-selectable tr-selected" : "tr-selectable"}
                    tabIndex={0}
                    aria-selected={selected}
                    onClick={() => inspector.openInspector(t.trip_id)}
                    onKeyDown={(e) => {
                      if (e.target !== e.currentTarget) return;
                      if (e.key === "Enter" || e.key === " ") {
                        e.preventDefault();
                        inspector.openInspector(t.trip_id);
                      }
                    }}
                  >
                    <td className="b num nowrap">{t.planned_start}</td>
                    <td>
                      <span className="b">{t.route_code}</span> {t.route_name}{" "}
                      <span className="mut fs12">{dir}</span>
                    </td>
                    <td className="nowrap">
                      <span className="row nowrap" style={{ gap: 6 }}>
                        <span
                          className={
                            t.unit_online ? "dotc dotc-green live-pulse" : "dotc dotc-muted"
                          }
                          title={
                            t.unit_uid
                              ? t.unit_online
                                ? "Unit online"
                                : "Unit offline"
                              : "No unit installed"
                          }
                          aria-hidden="true"
                        />
                        <span>{t.bus_label}</span>
                        <span className="mut fs12 num">{t.bus_reg_no}</span>
                      </span>
                    </td>
                    <td className="num nowrap">
                      <span className="sb6">
                        {t.boarded_count}/{t.expected_riders}
                      </span>
                      {(t.alighted_count > 0 || t.absent_count > 0) && (
                        <div className="mut fs12">
                          {t.alighted_count > 0 ? `${t.alighted_count} dropped` : ""}
                          {t.alighted_count > 0 && t.absent_count > 0 ? " · " : ""}
                          {t.absent_count > 0 ? `${t.absent_count} absent` : ""}
                        </div>
                      )}
                    </td>
                    <td className="nowrap">
                      <div className="row" style={{ gap: 6, flexWrap: "wrap" }}>
                        <span className={statusCls}>{statusLabel}</span>
                        {t.empty_sweep_clear && <span className="bd bd-green">Sweep clear</span>}
                      </div>
                    </td>
                  </tr>
                );
              })}
            </tbody>
          </table>
        </TableWrap>
      )}
    </section>
  ) : null;

  const triageCard = c ? (
    <SafetyAlertTriageCard
      alerts={openAlerts}
      totalOpen={c.alerts.open}
      requestsOpen={c.requests_open}
      absencesToday={c.absences_today}
      incidentsOpen={c.incidents_open}
      canAck={canLive && !readOnly}
      onInspectTrip={(tripId) => inspector.openInspector(tripId)}
    />
  ) : null;

  return (
    <>
      <PageHeader
        title="Dashboard"
        subtitle={`Today's ${v.destLower} transport status.`}
        actions={
          <div className="row" style={{ gap: 8, flexWrap: "wrap" }}>
            {isSchoolWide && <CampusScopeSelect value={campusId} onChange={setCampusId} />}
            {dash.dataUpdatedAt > 0 && (
              <span className="mut fs12 num nowrap">
                Updated {formatTime(new Date(dash.dataUpdatedAt).toISOString())}
              </span>
            )}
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
        }
      />

      {dash.error && <ErrorBanner message={dash.error.message} />}
      {dash.isPending && !c && <LoadingCards count={4} />}

      {c && (
        <>
          <div className="dash-kpis-4" role="group" aria-label="Operations filters">
            <KpiButton
              icon={<Navigation size={16} />}
              value={activeCount}
              label="Trips today"
              active={filter === "started"}
              onClick={() => toggleFilter("started")}
              foot={
                <>
                  <span>{c.trips.started} running</span>
                  <span className="sep" />
                  <span>{c.trips.scheduled} queued</span>
                  <span className="sep" />
                  <span>{c.trips.completed} done</span>
                </>
              }
            />
            <KpiButton
              icon={<UsersRound size={16} />}
              value={
                c.riders.expected_today > 0
                  ? `${c.riders.boarded_today} / ${c.riders.expected_today}`
                  : c.riders.boarded_today
              }
              label="Riders accounted"
              active={filter === "unboarded"}
              onClick={() => toggleFilter("unboarded")}
              foot={
                <>
                  <span>{c.riders.alighted_today} dropped</span>
                  <span className="sep" />
                  <span>{c.riders.absent_today} absent</span>
                  <span className="sep" />
                  <span className={c.riders.not_on_bus_today > 0 ? "c-red b" : undefined}>
                    {c.riders.not_on_bus_today} not on bus
                  </span>
                </>
              }
            />
            <KpiButton
              dot={c.buses.online > 0 ? "live" : c.buses.active > 0 ? "amber" : undefined}
              icon={<Radio size={16} />}
              value={`${c.buses.online} / ${c.buses.active}`}
              label="Buses & units online"
              active={filter === "offline"}
              onClick={() => toggleFilter("offline")}
              foot={
                <>
                  <span>{Math.max(0, c.buses.active - c.buses.online)} offline</span>
                  <span className="sep" />
                  <span className={c.sweeps.units_antenna_warn > 0 ? "c-orange b" : undefined}>
                    {c.sweeps.units_antenna_warn} antenna warn
                  </span>
                </>
              }
            />
            <KpiButton
              dot={c.alerts.critical > 0 ? "red" : c.alerts.open > 0 ? "amber" : undefined}
              icon={<AlertTriangle size={16} />}
              value={c.alerts.open}
              label="Safety & desk queue"
              onClick={() => nav(canLive ? "/alerts" : "/incidents")}
              foot={
                <>
                  <span className={c.alerts.critical > 0 ? "c-red b" : undefined}>
                    {c.alerts.critical} critical
                  </span>
                  <span className="sep" />
                  <span>{c.alerts.high} high</span>
                  <span className="sep" />
                  <span>{c.requests_open} req</span>
                  <span className="sep" />
                  <span>{c.incidents_open} inc</span>
                </>
              }
            />
          </div>

          <section className="dash-analytics mt12" aria-label="Daily analytics">
            <div className="analytic-pane">
              <div className="analytic-head">
                <span className="analytic-title">Trip progress</span>
                <span className="analytic-meta">{totalTrips} scheduled</span>
              </div>
              <DonutRing
                ariaLabel="Today's trip progress breakdown"
                centerValue={totalTrips}
                centerLabel="today"
                segments={[
                  { label: "Running", value: c.trips.started, color: "var(--brand)" },
                  { label: "Done", value: c.trips.completed, color: "var(--green)" },
                  { label: "Queued", value: c.trips.scheduled, color: "var(--orange)" },
                  { label: "Cancelled", value: c.trips.cancelled, color: "var(--muted)" },
                ]}
              />
            </div>

            <div className="analytic-pane">
              <div className="analytic-head">
                <span className="analytic-title">Rider accountability</span>
                <span className="analytic-meta">{c.riders.expected_today} expected</span>
              </div>
              <DonutRing
                ariaLabel="Today's rider accountability breakdown"
                total={c.riders.expected_today}
                centerValue={c.riders.expected_today}
                centerLabel="expected"
                segments={[
                  {
                    label: "On bus",
                    value: Math.max(0, c.riders.boarded_today - c.riders.alighted_today),
                    color: "var(--brand)",
                  },
                  { label: "Dropped", value: c.riders.alighted_today, color: "var(--green)" },
                  {
                    label: "Declared absent",
                    value: c.riders.absent_today,
                    color: "var(--orange)",
                  },
                  { label: "Not on bus", value: c.riders.not_on_bus_today, color: "var(--red)" },
                ]}
              />
            </div>

            <div className="analytic-pane">
              <div className="analytic-head">
                <span className="analytic-title">Boarding & drop cadence</span>
                <span className="analytic-meta">30-min IST</span>
              </div>
              <ActivityBars buckets={c.activity_buckets ?? []} />
            </div>
          </section>

          <section className="sweep-strip mt12" aria-label="Unit health and compliance">
            <div className="sweep-cell">
              <div className="sweep-cell-head">
                <span>Verified empty-bus sweeps</span>
                <ShieldCheck size={14} aria-hidden="true" />
              </div>
              <div className="sweep-cell-val">{c.sweeps.empty_scans_clear}</div>
              <div className="sweep-cell-sub">Cleared after trips today</div>
            </div>

            <div className="sweep-cell">
              <div className="sweep-cell-head">
                <span>Left-on-bus alerts</span>
              </div>
              <div
                className={
                  c.sweeps.left_on_bus_open > 0 ? "sweep-cell-val c-red" : "sweep-cell-val"
                }
              >
                {c.sweeps.left_on_bus_open}
              </div>
              <div className="sweep-cell-sub">
                {c.sweeps.left_on_bus_open > 0 ? (
                  <Link to="/alerts">Open alerts queue</Link>
                ) : (
                  "No open alerts"
                )}
              </div>
            </div>

            <div className="sweep-cell">
              <div className="sweep-cell-head">
                <span>4-antenna / reader warnings</span>
              </div>
              <div
                className={
                  c.sweeps.units_antenna_warn > 0 ? "sweep-cell-val c-orange" : "sweep-cell-val"
                }
              >
                {c.sweeps.units_antenna_warn}
              </div>
              <div className="sweep-cell-sub">
                {c.sweeps.units_antenna_warn > 0
                  ? "R300 / antenna check due"
                  : "Reporting units normal"}
              </div>
            </div>

            <div className="sweep-cell">
              <div className="sweep-cell-head">
                <span>30-day compliance</span>
              </div>
              <div className={complianceTotal > 0 ? "sweep-cell-val c-orange" : "sweep-cell-val"}>
                {complianceTotal}
              </div>
              <div className="sweep-cell-sub num">
                {canTransport ? (
                  <>
                    <Link to="/fleet">{c.compliance.vehicle_docs_expiring_30d} bus docs</Link>
                    {" · "}
                    <Link to="/fleet/crew">
                      {c.compliance.crew_licences_expiring_30d} crew licences
                    </Link>
                  </>
                ) : (
                  `${c.compliance.vehicle_docs_expiring_30d} bus docs · ${c.compliance.crew_licences_expiring_30d} crew licences`
                )}
              </div>
            </div>
          </section>

          <div className="mt12">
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
                  <span className={TRIP_BADGE[inspectedTrip.status][1]}>
                    {TRIP_BADGE[inspectedTrip.status][0]}
                  </span>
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
              {inspectorOpen ? (
                <>
                  {liveEnabled && canLive && (
                    <DockedFleetMap
                      focusVehicleId={inspectedTrip?.vehicle_id ?? null}
                      onSelectTrip={(tripId) => inspector.openInspector(tripId)}
                    />
                  )}
                  {tripsBoardCard}
                  <div className="mt12">{triageCard}</div>
                </>
              ) : (
                <div className="dash-ops-layout">
                  <div style={{ minWidth: 0 }}>
                    {liveEnabled && canLive && (
                      <DockedFleetMap
                        focusVehicleId={null}
                        onSelectTrip={(tripId) => inspector.openInspector(tripId)}
                      />
                    )}
                    {tripsBoardCard}
                  </div>
                  {triageCard}
                </div>
              )}
            </SplitWorkspace>
          </div>
        </>
      )}

      {links.length > 0 && (
        <section className="card mt12">
          <div className="card-h">
            <span className="card-t">Quick links</span>
          </div>
          <div className="card-b">
            <div className="quick-links">
              {links.map((l) => {
                const Icon = l.icon;
                return (
                  <Link key={l.to} className="quick-link" to={l.to}>
                    <Icon size={17} aria-hidden="true" />
                    <span>{l.label}</span>
                  </Link>
                );
              })}
            </div>
          </div>
        </section>
      )}
    </>
  );
}

function SafetyAlertTriageCard(props: {
  alerts: DashboardOpenAlert[];
  totalOpen: number;
  requestsOpen: number;
  absencesToday: number;
  incidentsOpen: number;
  canAck: boolean;
  onInspectTrip: (tripId: number) => void;
}) {
  const ack = useAckFromInbox();
  return (
    <section className="card" aria-label="Safety alert triage">
      <div className="card-h">
        <div className="row" style={{ gap: 8 }}>
          <span className="card-t">Safety alerts</span>
          <span className="mut fs12 num">{props.totalOpen} open</span>
        </div>
        <Link className="btn btn-outline btn-sm" to="/alerts">
          All alerts
        </Link>
      </div>
      {ack.error && (
        <div style={{ padding: "10px 16px 0" }}>
          <ErrorBanner message={ack.error.message} />
        </div>
      )}
      {props.alerts.length === 0 ? (
        <div className="card-b mut fs13">No open safety alerts right now.</div>
      ) : (
        <div className="triage-list">
          {props.alerts.map((a) => {
            const dotCls =
              a.severity === "critical"
                ? "dotc dotc-red"
                : a.severity === "high"
                  ? "dotc dotc-amber"
                  : "dotc dotc-blue";
            const metaParts = [
              a.vehicle_label,
              a.route_code,
              a.status === "acknowledged" ? "Acknowledged" : null,
            ].filter(Boolean);
            const busy = ack.isPending && ack.variables === a.id;
            return (
              <div key={a.id} className="triage-item">
                <div className="triage-item-top">
                  <div className="row" style={{ gap: 8, alignItems: "flex-start", minWidth: 0 }}>
                    <span className={dotCls} style={{ marginTop: 5 }} aria-hidden="true" />
                    <span className="triage-msg">{a.message}</span>
                  </div>
                  <span className="triage-meta nowrap">{formatTime(a.at)}</span>
                </div>
                {metaParts.length > 0 && <div className="triage-meta">{metaParts.join(" · ")}</div>}
                <div className="triage-actions">
                  {props.canAck && a.status === "open" && (
                    <button
                      type="button"
                      className={
                        a.severity === "critical"
                          ? "btn btn-primary btn-sm"
                          : "btn btn-outline btn-sm"
                      }
                      disabled={busy}
                      onClick={() => ack.mutate(a.id)}
                    >
                      {busy ? "Saving…" : "Acknowledge"}
                    </button>
                  )}
                  {a.trip_id != null && (
                    <button
                      type="button"
                      className="btn btn-outline btn-sm"
                      onClick={() => props.onInspectTrip(a.trip_id as number)}
                    >
                      Inspect trip
                    </button>
                  )}
                </div>
              </div>
            );
          })}
        </div>
      )}
      <div
        className="card-b fs12 num"
        style={{
          borderTop: "1px solid var(--line)",
          display: "flex",
          flexWrap: "wrap",
          gap: "8px 14px",
        }}
      >
        <Link to="/requests">{props.requestsOpen} requests</Link>
        <Link to="/absences">{props.absencesToday} absent today</Link>
        <Link to="/incidents">{props.incidentsOpen} incidents</Link>
      </div>
    </section>
  );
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
    const scans = [...(scansQ.data.departure ?? []), ...(scansQ.data.arrived ? [scansQ.data.arrived] : [])];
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
                  Not read: {missing.map((x) => x.name).join(", ")}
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
            { label: "Boarded", value: t.boarded_count, mono: true },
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
  if (!board.data || withFix.length === 0) return null;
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
      className="card mb12"
      height="clamp(240px, 34vh, 320px)"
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
        fillColor: b.online ? (b.trip ? "#137a3e" : "#20309a") : "#94a3b8",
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
      className="card mb12"
      style={{ height: 260, overflow: "hidden" }}
      role="application"
      aria-label="Live fleet map"
    />
  );
}
