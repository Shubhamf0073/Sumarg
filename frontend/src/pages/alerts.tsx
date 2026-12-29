import { skipToken, useQuery } from "@tanstack/react-query";
import { Bell, ChevronDown, ChevronRight, ExternalLink, RefreshCw, Volume2, VolumeX } from "lucide-react";
import { useMemo, useState } from "react";
import { Link } from "react-router";
import type { OpenAlert } from "../api/alerts";
import { useMe } from "../api/auth";
import {
  type AlertStatus,
  type InboxAlert,
  useAckFromInbox,
  useAlerts,
  useClearUnitSOS,
  useResolveAlert,
} from "../api/inbox";
import { ALERT_KIND, SEVERITY_BADGE } from "../lib/alert-kinds";
import { formatDate, formatTime, todayIST } from "../lib/dates";
import { useFeatures } from "../lib/features";
import { can } from "../lib/perms";
import { useAlertSound } from "../shell/alert-bell";
import { Field } from "../shell/field";
import { EmptyState, ErrorBanner, LoadingTable, PageHeader, TableWrap } from "../shell/ui";

const IST = "Asia/Kolkata";
const KIND = ALERT_KIND;
const SEVERITY = SEVERITY_BADGE;

const FILTERS: [AlertStatus, string][] = [
  ["open", "Open"],
  ["acknowledged", "Acknowledged"],
  ["resolved", "Resolved"],
];

function istDateKey(iso: string): string {
  return todayIST(new Date(iso));
}

function isMorningIST(now = new Date()): boolean {
  const hour = Number(
    new Intl.DateTimeFormat("en-GB", { timeZone: IST, hour: "2-digit", hour12: false }).format(now),
  );
  const minute = Number(
    new Intl.DateTimeFormat("en-GB", { timeZone: IST, minute: "2-digit" }).format(now),
  );
  return hour < 12 || (hour === 12 && minute < 30);
}

function formatRelative(iso: string): string {
  const diffMin = Math.round((Date.now() - Date.parse(iso)) / 60_000);
  if (diffMin < 1) return "Just now";
  if (diffMin < 60) return `${diffMin}m ago`;
  const diffHr = Math.floor(diffMin / 60);
  if (diffHr < 24) return `${diffHr}h ago`;
  const diffDay = Math.floor(diffHr / 24);
  return `${diffDay}d ago`;
}

function formatShortDay(iso: string): string {
  return new Intl.DateTimeFormat("en-IN", {
    timeZone: IST,
    day: "numeric",
    month: "short",
  }).format(new Date(iso));
}

function isCriticalRow(a: InboxAlert): boolean {
  return a.severity === "critical" || a.kind === "not_on_bus" || a.kind === "left_on_bus";
}

function studentCountFor(a: InboxAlert): number {
  const raw = a.students && a.students.length > 0 ? a.students : a.student ? [a.student] : [];
  return raw.filter((x) => x != null).length;
}

function whatHappened(a: InboxAlert): string {
  const rawStudents =
    a.students && a.students.length > 0 ? a.students : a.student ? [a.student] : [];
  const students = rawStudents.filter((x): x is NonNullable<typeof x> => x != null);
  if (students.length === 1) {
    const name = students[0]?.label ?? "Student";
    if (a.kind === "not_on_bus") return `${name} — not detected at stop or on bus`;
    if (a.kind === "left_on_bus") return `${name} — still read inside bus after trip`;
    return name;
  }
  if (students.length > 1) {
    const head = students
      .slice(0, 3)
      .map((x) => x.label)
      .join(", ");
    const tail = students.length > 3 ? ` +${students.length - 3} more` : "";
    if (a.kind === "not_on_bus") return `${head}${tail} — not detected at stop`;
    return `${head}${tail}`;
  }
  return KIND[a.kind] ?? a.kind;
}

/** A few facts from `details` worth a line (docs/05 §4): episode end, max, a unit's clear. */
function facts(a: InboxAlert): string[] {
  const d = (a.details ?? {}) as Record<string, unknown>;
  const out: string[] = [];
  if (a.kind === "overspeed" && typeof d.max === "number") out.push(`max ${d.max} km/h`);
  if (a.kind === "route_deviation" && typeof d.max === "number") out.push(`up to ${d.max} m off`);
  if (typeof d.ended_at === "string") out.push(`ended ${formatTime(d.ended_at)}`);
  if (typeof d.restored_at === "string") out.push(`power back ${formatTime(d.restored_at)}`);
  if (typeof d.cleared_at === "string") out.push(`cleared at the unit ${formatTime(d.cleared_at)}`);
  else if (typeof d.clear_requested_at === "string")
    out.push(`unit asked to clear ${formatTime(d.clear_requested_at)}`);
  if (a.kind === "not_on_bus" && Array.isArray(d.cleared) && d.cleared.length > 0)
    out.push(`${d.cleared.length} found on another bus`);
  if (typeof d.pushes === "number" && d.pushes > 1) out.push(`${d.pushes} push rounds`);
  return out;
}

type EarlierGroup = {
  key: string;
  kind: string;
  dateKey: string;
  dateLabel: string;
  severity: InboxAlert["severity"];
  alerts: InboxAlert[];
  studentTotal: number;
  busSummary: string;
};

function groupEarlierAlerts(list: InboxAlert[]): EarlierGroup[] {
  const map = new Map<string, InboxAlert[]>();
  for (const a of list) {
    const dk = istDateKey(a.at);
    const key = `${a.kind}:${dk}`;
    const bucket = map.get(key) ?? [];
    bucket.push(a);
    map.set(key, bucket);
  }
  const out: EarlierGroup[] = [];
  for (const [key, group] of map.entries()) {
    const first = group[0];
    if (!first) continue;
    const busNames = Array.from(
      new Set(group.map((x) => x.bus?.label).filter((x): x is string => Boolean(x))),
    ).sort();
    const busSummary =
      busNames.length === 0
        ? "Campus-wide"
        : busNames.length === 1
          ? busNames[0] ?? ""
          : busNames.length === 2
            ? `${busNames[0]} and ${busNames[1]}`
            : `${busNames[0]} to ${busNames[busNames.length - 1]}`;
    const studentTotal = group.reduce((sum, x) => sum + studentCountFor(x), 0);
    const sev: InboxAlert["severity"] = group.some((x) => x.severity === "critical")
      ? "critical"
      : group.some((x) => x.severity === "high")
        ? "high"
        : "normal";
    out.push({
      key,
      kind: first.kind,
      dateKey: istDateKey(first.at),
      dateLabel: formatShortDay(first.at),
      severity: sev,
      alerts: group,
      studentTotal,
      busSummary,
    });
  }
  out.sort((a, b) => b.dateKey.localeCompare(a.dateKey));
  return out;
}

/**
 * `/alerts`: ADR A44 v2.1 Grouped Alerts Inbox.
 * Segmented `Open | Acknowledged | Resolved` filter, working alert sound toggle,
 * and client-side IST grouping into `This morning` / `Today` vs expandable `Still open from earlier days`.
 */
export function AlertsPage() {
  const me = useMe();
  const canAct = can(new Set(me.data?.permissions ?? []), "live") && !me.data?.read_only;
  const sound = useAlertSound();
  const [status, setStatus] = useState<AlertStatus>("open");
  const alerts = useAlerts(status);
  const [expandedAlertId, setExpandedAlertId] = useState<number | null>(null);
  const [expandedGroups, setExpandedGroups] = useState<Set<string>>(() => new Set());

  const openAlertsCache = useQuery<{ items: OpenAlert[]; more: boolean }>({
    queryKey: ["school", "alerts", "open"],
    queryFn: skipToken,
  });

  const rows = alerts.data?.pages.flatMap((p) => p.items ?? []) ?? [];
  const today = todayIST();

  const { todayRows, earlierRows } = useMemo(() => {
    const t: InboxAlert[] = [];
    const e: InboxAlert[] = [];
    for (const a of rows) {
      if (istDateKey(a.at) === today) t.push(a);
      else e.push(a);
    }
    return { todayRows: t, earlierRows: e };
  }, [rows, today]);

  const earlierGroups = useMemo(() => groupEarlierAlerts(earlierRows), [earlierRows]);

  const cachedOpenLen = openAlertsCache.data?.items?.length ?? 0;
  const openCountLabel =
    status === "open" && alerts.data
      ? alerts.hasNextPage
        ? `${rows.length}+`
        : String(rows.length)
      : cachedOpenLen > 0
        ? openAlertsCache.data?.more
          ? `${cachedOpenLen}+`
          : String(cachedOpenLen)
        : null;

  const subtitle =
    status === "open"
      ? `${todayRows.length} from today, ${earlierRows.length}${alerts.hasNextPage ? "+" : ""} still open from earlier days`
      : status === "acknowledged"
        ? `${todayRows.length} acknowledged today, ${earlierRows.length} from earlier days`
        : "Resolved alerts across your scope.";

  const todayHeading = isMorningIST() ? "This morning" : "Today";
  const earlierHeading =
    status === "open" ? "Still open from earlier days" : "From earlier days";

  function toggleGroup(key: string) {
    setExpandedGroups((prev) => {
      const next = new Set(prev);
      if (next.has(key)) next.delete(key);
      else next.add(key);
      return next;
    });
  }

  return (
    <>
      <PageHeader
        title="Alerts"
        subtitle={subtitle}
        actions={
          <div className="row" style={{ gap: 8, flexWrap: "wrap" }}>
            <button
              type="button"
              className={sound.enabled ? "alerts-sound-btn is-on" : "alerts-sound-btn"}
              onClick={sound.toggle}
              aria-pressed={sound.enabled}
            >
              {sound.enabled ? (
                <Volume2 size={15} aria-hidden="true" />
              ) : (
                <VolumeX size={15} aria-hidden="true" />
              )}
              <span>{sound.enabled ? "Alert sound on" : "Turn alert sound on"}</span>
            </button>
            <button
              className="btn btn-outline"
              type="button"
              disabled={alerts.isFetching}
              onClick={() => alerts.refetch()}
            >
              <RefreshCw
                size={15}
                className={alerts.isFetching ? "sf-spin" : undefined}
                aria-hidden="true"
              />
              Refresh
            </button>
          </div>
        }
      />

      <div className="mb12">
        <div className="alerts-segmented" role="tablist" aria-label="Alert status">
          {FILTERS.map(([k, label]) => (
            <button
              key={k}
              type="button"
              role="tab"
              aria-selected={status === k}
              className={status === k ? "alerts-seg-btn is-active" : "alerts-seg-btn"}
              onClick={() => {
                setStatus(k);
                setExpandedAlertId(null);
              }}
            >
              <span>{label}</span>
              {k === "open" && openCountLabel && <span className="bd bd-red">{openCountLabel}</span>}
            </button>
          ))}
        </div>
      </div>

      {alerts.error && <ErrorBanner message={alerts.error.message} />}

      {alerts.isPending && !alerts.data ? (
        <section className="card">
          <LoadingTable rows={5} cols={5} />
        </section>
      ) : alerts.data && rows.length === 0 ? (
        <section className="card">
          <EmptyState
            icon={<Bell size={22} />}
            title="No alerts here"
            description="Alerts matching this status will appear automatically."
          />
        </section>
      ) : status === "resolved" ? (
        <section className="card">
          <AlertTable
            rows={rows}
            canAct={canAct}
            expandedAlertId={expandedAlertId}
            onToggleAlert={(id) => setExpandedAlertId(expandedAlertId === id ? null : id)}
          />
          {alerts.hasNextPage && (
            <div className="card-b" style={{ borderTop: "1px solid var(--line)" }}>
              <button
                className="btn btn-outline"
                type="button"
                disabled={alerts.isFetchingNextPage}
                onClick={() => alerts.fetchNextPage()}
              >
                Show older
              </button>
            </div>
          )}
        </section>
      ) : (
        <div className="g" style={{ gap: 16 }}>
          {/* Today / This morning */}
          <section className="card">
            <div className="alerts-group-head">
              <span>{todayHeading}</span>
              <span className="num">{todayRows.length}</span>
            </div>
            {todayRows.length === 0 ? (
              <div className="card-b mut fs13">No {status} alerts raised today.</div>
            ) : (
              <AlertTable
                rows={todayRows}
                canAct={canAct}
                expandedAlertId={expandedAlertId}
                onToggleAlert={(id) => setExpandedAlertId(expandedAlertId === id ? null : id)}
              />
            )}
          </section>

          {/* Still open from earlier days (rolled up by kind + IST date) */}
          {earlierGroups.length > 0 && (
            <section className="card">
              <div className="alerts-group-head">
                <span>{earlierHeading}</span>
                <span className="num">{earlierRows.length}</span>
              </div>
              {earlierGroups.map((g) => {
                const isOpen = expandedGroups.has(g.key);
                const metaParts: string[] = [];
                if (g.studentTotal > 0) {
                  metaParts.push(`${g.studentTotal} ${g.studentTotal === 1 ? "student" : "students"}`);
                }
                metaParts.push(g.busSummary);
                metaParts.push(g.dateLabel);
                return (
                  <div key={g.key}>
                    <div className="alerts-rollup-row">
                      <div className="alerts-rollup-info">
                        <span className={SEVERITY[g.severity]}>{KIND[g.kind] ?? g.kind}</span>
                        <span className="num">{metaParts.join(" · ")}</span>
                      </div>
                      <button
                        type="button"
                        className="btn btn-outline btn-sm"
                        aria-expanded={isOpen}
                        onClick={() => toggleGroup(g.key)}
                      >
                        {isOpen ? (
                          <ChevronDown size={14} aria-hidden="true" />
                        ) : (
                          <ChevronRight size={14} aria-hidden="true" />
                        )}
                        {isOpen
                          ? `Hide ${g.alerts.length} ${g.alerts.length === 1 ? "alert" : "alerts"}`
                          : `Review ${g.alerts.length} ${g.alerts.length === 1 ? "alert" : "alerts"}`}
                      </button>
                    </div>
                    {isOpen && (
                      <div className="alerts-rollup-body">
                        <AlertTable
                          rows={g.alerts}
                          canAct={canAct}
                          expandedAlertId={expandedAlertId}
                          onToggleAlert={(id) =>
                            setExpandedAlertId(expandedAlertId === id ? null : id)
                          }
                        />
                      </div>
                    )}
                  </div>
                );
              })}
            </section>
          )}

          {alerts.hasNextPage && (
            <div>
              <button
                className="btn btn-outline"
                type="button"
                disabled={alerts.isFetchingNextPage}
                onClick={() => alerts.fetchNextPage()}
              >
                Show older
              </button>
            </div>
          )}
        </div>
      )}
    </>
  );
}

function AlertTable({
  rows,
  canAct,
  expandedAlertId,
  onToggleAlert,
}: {
  rows: InboxAlert[];
  canAct: boolean;
  expandedAlertId: number | null;
  onToggleAlert: (id: number) => void;
}) {
  const ack = useAckFromInbox();
  return (
    <>
      {ack.error && (
        <div style={{ padding: "12px 18px 0" }}>
          <ErrorBanner message={ack.error.message} />
        </div>
      )}
      <TableWrap>
        <table className="tbl">
          <thead>
            <tr>
              <th>Type</th>
              <th>What happened</th>
              <th>Bus and route</th>
              <th>Raised</th>
              <th style={{ textAlign: "right" }}>Actions</th>
            </tr>
          </thead>
          <tbody>
            {rows.map((a) => (
              <AlertRow
                key={a.id}
                alert={a}
                canAct={canAct}
                ackBusy={ack.isPending && ack.variables === a.id}
                onAck={() => ack.mutate(a.id)}
                open={expandedAlertId === a.id}
                onToggle={() => onToggleAlert(a.id)}
              />
            ))}
          </tbody>
        </table>
      </TableWrap>
    </>
  );
}

function AlertRow({
  alert: a,
  canAct,
  ackBusy,
  onAck,
  open,
  onToggle,
}: {
  alert: InboxAlert;
  canAct: boolean;
  ackBusy: boolean;
  onAck: () => void;
  open: boolean;
  onToggle: () => void;
}) {
  const f = facts(a);
  const critical = isCriticalRow(a) && a.status !== "resolved";

  return (
    <>
      <tr className={critical ? "alert-row-critical" : undefined}>
        <td className="nowrap">
          <span className={SEVERITY[a.severity]}>{KIND[a.kind] ?? a.kind}</span>
        </td>
        <td>
          <div className="sb6">{whatHappened(a)}</div>
          {f.length > 0 && <div className="mut fs12 mt4">{f.join(" · ")}</div>}
          {a.status === "resolved" && a.resolved_by && (
            <div className="mut fs12 mt4">Resolved by {a.resolved_by}</div>
          )}
          {a.status === "acknowledged" && a.acknowledged_by && (
            <div className="mut fs12 mt4">Acknowledged by {a.acknowledged_by}</div>
          )}
        </td>
        <td>
          <div>{a.bus?.label ?? <span className="mut">—</span>}</div>
          {a.route && <div className="mut fs12">{a.route.label}</div>}
        </td>
        <td className="nowrap num">
          <div className="sb6">{formatRelative(a.at)}</div>
          <div className="mut fs12">
            {formatTime(a.at)} · {formatDate(a.at)}
          </div>
        </td>
        <td className="nowrap" style={{ textAlign: "right" }}>
          <div className="row" style={{ justifyContent: "flex-end", gap: 6 }}>
            <button
              className={critical && !open ? "btn btn-sm btn-danger" : "btn btn-sm btn-outline"}
              type="button"
              onClick={onToggle}
            >
              {open ? "Close" : "Details"}
            </button>
            {canAct && a.status === "open" && (
              <button
                className="btn btn-sm btn-outline"
                type="button"
                disabled={ackBusy}
                onClick={onAck}
              >
                {ackBusy ? "Saving…" : "Acknowledge"}
              </button>
            )}
          </div>
        </td>
      </tr>
      {open && (
        <tr className="detail-row">
          <td colSpan={5}>
            <AlertDetail alert={a} canAct={canAct} />
          </td>
        </tr>
      )}
    </>
  );
}

function AlertDetail({ alert: a, canAct }: { alert: InboxAlert; canAct: boolean }) {
  const { sos } = useFeatures();
  const ack = useAckFromInbox();
  const resolve = useResolveAlert();
  const clear = useClearUnitSOS();
  const [resolution, setResolution] = useState("");
  const err = ack.error ?? resolve.error ?? clear.error;
  return (
    <div className="detail-panel">
      {a.lat != null && a.lon != null && (
        <div className="row fs13" style={{ gap: 8, flexWrap: "wrap" }}>
          <span className="mut">Position:</span>
          <a
            className="row num"
            style={{ gap: 4 }}
            href={`https://www.google.com/maps?q=${a.lat},${a.lon}`}
            target="_blank"
            rel="noreferrer"
          >
            {a.lat.toFixed(5)}, {a.lon.toFixed(5)}
            <ExternalLink size={13} aria-hidden="true" />
          </a>
        </div>
      )}
      {a.students && a.students.length > 1 && (
        <div className="fs13">
          <span className="mut">Students:</span>{" "}
          {a.students
            .filter((x): x is NonNullable<typeof x> => x != null)
            .map((x) => x.label)
            .join(", ")}
        </div>
      )}
      {a.trip_id != null && (
        <div>
          <Link to={`/trips?inspect=${a.trip_id}`} className="link fs13">
            Open trip
          </Link>
        </div>
      )}
      {a.resolution && (
        <div className="fs13">
          <span className="mut">Resolution:</span> {a.resolution}
        </div>
      )}
      {canAct && a.status !== "resolved" && (
        <div className="inline-form">
          {a.status === "open" && (
            <button
              className="btn btn-primary"
              type="button"
              disabled={ack.isPending}
              onClick={() => ack.mutate(a.id)}
            >
              Acknowledge
            </button>
          )}
          {sos && a.can_clear_unit && (
            <button
              className="btn btn-outline"
              type="button"
              disabled={clear.isPending}
              title="Sends SOS_CLEAR to the bus unit; the alert stays until acknowledged"
              onClick={() => clear.mutate(a.id)}
            >
              Clear SOS at the unit
            </button>
          )}
          <form
            className="inline-form"
            style={{ flex: "1 1 280px" }}
            onSubmit={(e) => {
              e.preventDefault();
              resolve.mutate({ id: a.id, resolution }, { onSuccess: () => setResolution("") });
            }}
          >
            <div style={{ flex: "1 1 220px", minWidth: 0 }}>
              <Field label="What was done">
                <input
                  className="inp"
                  required
                  maxLength={500}
                  placeholder="Called the driver; bus back on route"
                  value={resolution}
                  onChange={(e) => setResolution(e.target.value)}
                />
              </Field>
            </div>
            <button className="btn btn-outline" type="submit" disabled={resolve.isPending}>
              Resolve
            </button>
          </form>
        </div>
      )}
      {clear.isSuccess && (
        <ErrorBanner
          tone="info"
          message="The unit will be asked within a few seconds while it's online (for 10 minutes)."
        />
      )}
      {err && <ErrorBanner message={err.message} />}
    </div>
  );
}
