import { useState } from "react";
import { useMe } from "../api/auth";
import {
  type AlertStatus,
  type InboxAlert,
  useAckFromInbox,
  useAlerts,
  useClearUnitSOS,
  useResolveAlert,
} from "../api/inbox";
import { formatDate, formatTime } from "../lib/dates";
import { useFeatures } from "../lib/features";
import { can } from "../lib/perms";
import { Field } from "../shell/field";

const KIND: Record<string, string> = {
  sos: "SOS",
  overspeed: "Overspeed",
  route_deviation: "Off route",
  late_start: "Late start",
  delay: "Running late",
  unit_offline: "Unit offline",
  power_cut: "Power cut",
  tamper: "Tamper",
  not_dropped: "Not dropped",
  unknown_card: "Unknown card",
  inspection_failed: "Inspection failed",
};

const SEVERITY: Record<InboxAlert["severity"], string> = {
  critical: "bd bd-red",
  high: "bd bd-yellow",
  normal: "bd bd-gray",
};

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
      <div className="row mb12" style={{ justifyContent: "space-between", alignItems: "center" }}>
        <h1 className="fs20 b">Alerts</h1>
        <button
          className="btn btn-outline"
          type="button"
          disabled={alerts.isFetching}
          onClick={() => alerts.refetch()}
        >
          Refresh
        </button>
      </div>
      <div className="row mb12" style={{ gap: 8, flexWrap: "wrap" }}>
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
      {alerts.error && <p role="alert">{alerts.error.message}</p>}
      <section className="card">
        <div className="card-b">
          {alerts.data && rows.length === 0 ? (
            <p className="mut">No alerts here.</p>
          ) : (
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
          )}
          {alerts.hasNextPage && (
            <button
              className="btn btn-outline mt12"
              type="button"
              disabled={alerts.isFetchingNextPage}
              onClick={() => alerts.fetchNextPage()}
            >
              Show older
            </button>
          )}
        </div>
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
  return (
    <>
      <tr>
        <td>
          <div className="b">{formatTime(a.at)}</div>
          <div className="mut fs12">{formatDate(a.at)}</div>
        </td>
        <td>
          <span className={SEVERITY[a.severity]}>{KIND[a.kind] ?? a.kind}</span>
          {a.student && <span> · {a.student.label}</span>}
          {f.length > 0 && <div className="mut fs12">{f.join(" · ")}</div>}
        </td>
        <td>
          {a.bus?.label ?? <span className="mut">—</span>}
          {a.route && <span className="mut"> · {a.route.label}</span>}
        </td>
        <td>
          {STATUS[a.status]}
          {a.status === "resolved" && a.resolved_by && (
            <div className="mut fs12">by {a.resolved_by}</div>
          )}
          {a.status === "acknowledged" && a.acknowledged_by && (
            <div className="mut fs12">by {a.acknowledged_by}</div>
          )}
        </td>
        <td>
          <button className="btn btn-sm btn-outline" type="button" onClick={onToggle}>
            {open ? "Close" : "Details"}
          </button>
        </td>
      </tr>
      {open && (
        <tr>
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
    <div style={{ display: "grid", gap: 8 }}>
      {a.lat != null && a.lon != null && (
        <div>
          Position:{" "}
          <a
            href={`https://www.google.com/maps?q=${a.lat},${a.lon}`}
            target="_blank"
            rel="noreferrer"
          >
            {a.lat.toFixed(5)}, {a.lon.toFixed(5)}
          </a>
        </div>
      )}
      {a.resolution && <div>Resolution: {a.resolution}</div>}
      {canAct && a.status !== "resolved" && (
        <div className="row" style={{ gap: 12, flexWrap: "wrap", alignItems: "flex-end" }}>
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
            className="row"
            style={{ gap: 12, flexWrap: "wrap", alignItems: "flex-end" }}
            onSubmit={(e) => {
              e.preventDefault();
              resolve.mutate({ id: a.id, resolution }, { onSuccess: () => setResolution("") });
            }}
          >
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
            <button className="btn btn-outline" type="submit" disabled={resolve.isPending}>
              Resolve
            </button>
          </form>
        </div>
      )}
      {clear.isSuccess && (
        <p className="mut fs12">
          The unit will be asked within a few seconds while it's online (for 10 minutes).
        </p>
      )}
      {err && <p role="alert">{err.message}</p>}
    </div>
  );
}
