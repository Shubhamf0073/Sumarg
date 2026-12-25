import { Bell, ExternalLink, RefreshCw } from "lucide-react";
import { useState } from "react";
import { Link } from "react-router";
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
import { formatDate, formatTime } from "../lib/dates";
import { useFeatures } from "../lib/features";
import { can } from "../lib/perms";
import { Field } from "../shell/field";
import { EmptyState, ErrorBanner, LoadingTable, PageHeader, TableWrap } from "../shell/ui";

const KIND = ALERT_KIND;
const SEVERITY = SEVERITY_BADGE;

const STATUS: Record<InboxAlert["status"], string> = {
  open: "Open",
  acknowledged: "Acknowledged",
  resolved: "Resolved",
};

const FILTERS: [AlertStatus, string][] = [
  ["active", "Needs action"],
  ["open", "Open"],
  ["acknowledged", "Acknowledged"],
  ["resolved", "Resolved"],
];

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

/**
 * `/alerts`: the alerts inbox of my scope (docs/05 §4, §7). Acknowledge stops an SOS ringing; resolve closes an alert
 * with what was done; a unit SOS can be cleared at the unit (the bus's light/buzzer) — that doesn't acknowledge it.
 */
export function AlertsPage() {
  const me = useMe();
  const canAct = can(new Set(me.data?.permissions ?? []), "live") && !me.data?.read_only;
  const [status, setStatus] = useState<AlertStatus>("active");
  const alerts = useAlerts(status);
  const [open, setOpen] = useState<number | null>(null);
  const rows = alerts.data?.pages.flatMap((p) => p.items ?? []) ?? [];

  return (
    <>
      <PageHeader
        title="Alerts"
        subtitle="Review, acknowledge and resolve alerts across your scope."
        actions={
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
        }
      />
      <div className="filter-bar">
        {FILTERS.map(([k, label]) => (
          <button
            key={k}
            type="button"
            className={status === k ? "chipf on" : "chipf"}
            onClick={() => setStatus(k)}
          >
            {label}
          </button>
        ))}
      </div>
      {alerts.error && <ErrorBanner message={alerts.error.message} />}
      <section className="card">
        {alerts.isPending && !alerts.data ? (
          <LoadingTable rows={5} cols={5} />
        ) : alerts.data && rows.length === 0 ? (
          <EmptyState
            icon={<Bell size={22} />}
            title="No alerts here"
            description="Alerts matching this filter will appear automatically."
          />
        ) : (
          <TableWrap>
            <table className="tbl">
              <thead>
                <tr>
                  <th>When</th>
                  <th>Alert</th>
                  <th>Bus · route</th>
                  <th>Status</th>
                  <th />
                </tr>
              </thead>
              <tbody>
                {rows.map((a) => (
                  <AlertRow
                    key={a.id}
                    alert={a}
                    canAct={canAct}
                    open={open === a.id}
                    onToggle={() => setOpen(open === a.id ? null : a.id)}
                  />
                ))}
              </tbody>
            </table>
          </TableWrap>
        )}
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
    </>
  );
}

function AlertRow({
  alert: a,
  canAct,
  open,
  onToggle,
}: {
  alert: InboxAlert;
  canAct: boolean;
  open: boolean;
  onToggle: () => void;
}) {
  const f = facts(a);
  const rawStudents =
    a.students && a.students.length > 0 ? a.students : a.student ? [a.student] : [];
  const students = rawStudents.filter((x): x is NonNullable<typeof x> => x != null);
  const studentSummary =
    students.length === 1
      ? (students[0]?.label ?? null)
      : students.length > 1
        ? `${students
            .slice(0, 3)
            .map((x) => x.label)
            .join(", ")}${students.length > 3 ? ` +${students.length - 3} more` : ""}`
        : null;
  return (
    <>
      <tr>
        <td className="nowrap num">
          <div className="sb6">{formatTime(a.at)}</div>
          <div className="mut fs12">{formatDate(a.at)}</div>
        </td>
        <td>
          <span className={SEVERITY[a.severity]}>{KIND[a.kind] ?? a.kind}</span>
          {studentSummary && <span> · {studentSummary}</span>}
          {f.length > 0 && <div className="mut fs12 mt4">{f.join(" · ")}</div>}
        </td>
        <td>
          {a.bus?.label ?? <span className="mut">—</span>}
          {a.route && <span className="mut"> · {a.route.label}</span>}
        </td>
        <td className="nowrap">
          <div>{STATUS[a.status]}</div>
          {a.status === "resolved" && a.resolved_by && (
            <div className="mut fs12">by {a.resolved_by}</div>
          )}
          {a.status === "acknowledged" && a.acknowledged_by && (
            <div className="mut fs12">by {a.acknowledged_by}</div>
          )}
        </td>
        <td style={{ textAlign: "right" }}>
          <button className="btn btn-sm btn-outline" type="button" onClick={onToggle}>
            {open ? "Close" : "Details"}
          </button>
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
          <Link to="/trips" className="link fs13">
            Open trips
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
