import { Route as RouteIcon } from "lucide-react";
import { useState } from "react";
import { useMe } from "../api/auth";
import { useRoutes } from "../api/routes";
import {
  type ScanList,
  type Trip,
  TripRunning,
  useAddTrip,
  useCancelTrip,
  useEndTrip,
  useStartTrip,
  useTripScans,
  useTrips,
} from "../api/trips";
import { formatTime, todayIST } from "../lib/dates";
import { can } from "../lib/perms";
import { useVocab, type Vocab } from "../lib/vocab";
import { Field } from "../shell/field";
import { EmptyState, ErrorBanner, LoadingTable, PageHeader, TableWrap } from "../shell/ui";

const STATUS: Record<Trip["status"], [string, string]> = {
  scheduled: ["Scheduled", "bd bd-blue"],
  started: ["Running", "bd bd-green"],
  completed: ["Done", "bd bd-gray"],
  cancelled: ["Cancelled", "bd bd-red"],
};

const SHIFT: Record<Trip["route"]["shift"], string> = {
  regular: "",
  half_day: "Half day",
  activity: "Activity",
};

/**
 * `/trips`: one day's trips (docs/05 §1). Regular routes get theirs at 00:30 on school days; a half-day or activity
 * trip is added here by hand, today up to 30 days ahead. A trip that hasn't started can be cancelled with a reason;
 * adding a cancelled one again brings it back.
 */
export function TripsPage() {
  const me = useMe();
  const v = useVocab();
  const perms = new Set(me.data?.permissions ?? []);
  const canEdit = can(perms, "transport") && !me.data?.read_only;
  const [date, setDate] = useState(todayIST());
  const trips = useTrips(date);
  const [open, setOpen] = useState<number | null>(null);
  const rows = [...(trips.data ?? [])].sort(
    (a, b) =>
      a.route.planned_start.localeCompare(b.route.planned_start) ||
      a.route.code.localeCompare(b.route.code),
  );

  return (
    <>
      <PageHeader
        title="Trips"
        subtitle="Daily trip schedule, cabin scans and manual start/end controls."
      />
      <div className="filter-bar">
        <Field label="Day">
          <input
            className="inp"
            type="date"
            value={date}
            onChange={(e) => e.target.value && setDate(e.target.value)}
          />
        </Field>
        <button className="btn btn-outline" type="button" onClick={() => setDate(todayIST())}>
          Today
        </button>
      </div>
      {canEdit && <AddTrip date={date} v={v} />}
      {trips.error && <ErrorBanner message={trips.error.message} />}
      <section className="card">
        <div className="card-h">
          <span className="card-t num">
            {rows.length} {rows.length === 1 ? "trip" : "trips"}
          </span>
        </div>
        {trips.isPending && !trips.data ? (
          <LoadingTable rows={5} cols={6} />
        ) : trips.data && rows.length === 0 ? (
          <EmptyState
            icon={<RouteIcon size={22} />}
            title="No trips this day"
            description={`Regular routes schedule automatically on ${v.destLower} days at 00:30.`}
          />
        ) : (
          <TableWrap>
            <table className="tbl">
              <thead>
                <tr>
                  <th>Start</th>
                  <th>Route</th>
                  <th>Bus</th>
                  <th>Driver</th>
                  <th>Status</th>
                  <th />
                </tr>
              </thead>
              <tbody>
                {rows.map((t) => (
                  <TripRow
                    key={t.id}
                    trip={t}
                    v={v}
                    open={open === t.id}
                    canEdit={canEdit}
                    onToggle={() => setOpen(open === t.id ? null : t.id)}
                  />
                ))}
              </tbody>
            </table>
          </TableWrap>
        )}
      </section>
    </>
  );
}

function TripRow({
  trip: t,
  v,
  open,
  canEdit,
  onToggle,
}: {
  trip: Trip;
  v: Vocab;
  open: boolean;
  canEdit: boolean;
  onToggle: () => void;
}) {
  const dir = t.route.direction === "to_school" ? v.toDest.toLowerCase() : v.fromDest.toLowerCase();
  const [label, cls] = STATUS[t.status];
  return (
    <>
      <tr>
        <td className="b num nowrap">{t.route.planned_start}</td>
        <td>
          <span className="b">{t.route.code}</span> {t.route.name}{" "}
          <span className="mut fs12">
            {dir}
            {SHIFT[t.route.shift] && ` · ${SHIFT[t.route.shift]}`}
          </span>
        </td>
        <td className="nowrap">
          {t.vehicle.label} <span className="mut fs12 m5">{t.vehicle.reg_no}</span>
        </td>
        <td>{t.driver?.name ?? <span className="mut">—</span>}</td>
        <td>
          <div className="row" style={{ gap: 6, flexWrap: "wrap" }}>
            <span className={cls}>{label}</span>
            {t.cancel_reason && <span className="mut fs12">{t.cancel_reason}</span>}
          </div>
        </td>
        <td style={{ textAlign: "right" }}>
          <button className="btn btn-sm btn-outline" type="button" onClick={onToggle}>
            {open ? "Close" : "Details"}
          </button>
        </td>
      </tr>
      {open && (
        <tr className="detail-row">
          <td colSpan={6}>
            <TripDetail trip={t} canEdit={canEdit} />
          </td>
        </tr>
      )}
    </>
  );
}

function TripDetail({ trip: t, canEdit }: { trip: Trip; canEdit: boolean }) {
  const cancel = useCancelTrip();
  const [reason, setReason] = useState("");
  const [replaced, setReplaced] = useState(false);
  return (
    <div className="detail-panel">
      <div className="fs13">
        <span className="mut">Attendant:</span> {t.attendant?.name ?? "—"} ·{" "}
        <span className="mut">Unit:</span>{" "}
        <span className="m5">{t.unit_uid ?? "none on the bus"}</span>
      </div>
      {t.started_at && (
        <div className="fs13 num">
          Started {formatTime(t.started_at)}
          {t.started_by && ` (${t.started_by.replace("_", " ")})`}
          {t.ended_at && ` · ended ${formatTime(t.ended_at)}`}
          {t.distance_m != null && ` · ${(t.distance_m / 1000).toFixed(1)} km`}
        </div>
      )}
      {t.inspection_ok != null && (
        <div className="fs13">
          Inspection:{" "}
          <span className={t.inspection_ok ? "bd bd-green" : "bd bd-red"}>
            {t.inspection_ok ? "passed" : "failed"}
          </span>
        </div>
      )}
      {t.started_at && <CabinScans trip={t} />}
      {canEdit && <StartEnd trip={t} />}
      {canEdit && t.status === "scheduled" && (
        <form
          className="inline-form"
          onSubmit={(e) => {
            e.preventDefault();
            cancel.mutate(
              { id: t.id, version: t.version, reason, replaced },
              { onSuccess: () => setReason("") },
            );
          }}
        >
          <div style={{ flex: "1 1 200px", minWidth: 0 }}>
            <Field label="Reason">
              <input
                className="inp"
                required
                maxLength={200}
                placeholder="Bus breakdown"
                value={reason}
                onChange={(e) => setReason(e.target.value)}
              />
            </Field>
          </div>
          <label className="chkrow">
            <input
              type="checkbox"
              checked={replaced}
              onChange={(e) => setReplaced(e.target.checked)}
            />
            <span>Replaced by a half-day or activity bus: don't alert parents</span>
          </label>
          <button className="btn btn-outline" type="submit" disabled={cancel.isPending}>
            Cancel trip
          </button>
        </form>
      )}
      {canEdit && t.status === "scheduled" && (
        <p className="mut fs12">
          Unless ticked, the parents of this route's children get a "bus not running" message once
          app notifications are switched on; until then, phone them. Ticked: tell them the new bus
          and time yourself.
        </p>
      )}
      {cancel.error && <ErrorBanner message={cancel.error.message} />}
      {canEdit && t.status === "cancelled" && (
        <p className="mut fs12">Add this route below for the same day to bring the trip back.</p>
      )}
    </div>
  );
}

const SCAN_WHY: Record<ScanList["why"], string> = {
  arrived: "Arrived with",
  camp: "Campus boarding",
  dep: "Leaving campus",
};

/**
 * A Rev R trip's cabin scans (docs/05 §3): who each scan read and which of the route's students it didn't. A scan
 * whose full set wasn't known lists only the cards new on it, so "not read" isn't shown for it.
 */
function CabinScans({ trip: t }: { trip: Trip }) {
  const q = useTripScans(t.id, true);
  if (q.isPending) return <div className="mut fs12">Loading cabin scans…</div>;
  if (q.error) return <ErrorBanner message={q.error.message} />;
  const scans = [...(q.data.departure ?? []), ...(q.data.arrived ? [q.data.arrived] : [])];
  const route = q.data.route_students ?? [];
  const notBoarded = q.data.not_boarded ?? [];
  if (scans.length === 0 && notBoarded.length === 0) {
    return t.unit_uid ? <div className="mut fs12">No cabin scans kept for this trip.</div> : null;
  }
  return (
    <div style={{ display: "grid", gap: 6, paddingTop: 4 }}>
      {scans.map((s) => {
        const found = s.students ?? [];
        const read = new Set(found.map((x) => x.id));
        const missing = route.filter((x) => !read.has(x.id));
        return (
          <div key={`${s.why}-${s.at}`}>
            <span className="sb6 fs13">{SCAN_WHY[s.why]}</span>{" "}
            <span className="mut fs12 num">
              {formatTime(s.at)} · {found.length} read
              {s.unknown_cards > 0 && ` · ${s.unknown_cards} unknown card(s)`}
              {!s.known && " · partial scan"}
            </span>
            <div className="fs12 mt4">
              {found.map((x) => x.name + (x.on_route ? "" : " (other route)")).join(", ") || "—"}
            </div>
            {s.known && missing.length > 0 && (
              <div className="fs12 mut">Not read: {missing.map((x) => x.name).join(", ")}</div>
            )}
          </div>
        );
      })}
      {notBoarded.length > 0 && (
        <div style={{ display: "grid", gap: 4 }}>
          <div className="sb6 fs13">Not on the bus</div>
          {notBoarded.map((nb) => (
            <div
              key={`${nb.student_id}-${nb.at}`}
              className="row fs12"
              style={{ gap: 8, flexWrap: "wrap" }}
            >
              <span>{nb.student_name}</span>
              <span className="mut num">{formatTime(nb.at)}</span>
              {nb.cleared_at && (
                <span className="bd bd-green">
                  Found on {nb.cleared_bus_label ?? "another bus"} · {formatTime(nb.cleared_at)}
                </span>
              )}
            </div>
          ))}
        </div>
      )}
    </div>
  );
}

function AddTrip({ date, v }: { date: string; v: Vocab }) {
  const routes = useRoutes();
  const add = useAddTrip();
  const [route, setRoute] = useState("");
  const [note, setNote] = useState("");
  const usable = (routes.data ?? [])
    .filter((r) => r.is_active && r.vehicle_id != null)
    .sort(
      (a, b) =>
        (a.shift === "regular" ? 1 : 0) - (b.shift === "regular" ? 1 : 0) ||
        a.code.localeCompare(b.code),
    );

  return (
    <section className="card mb16">
      <div className="card-h">
        <span className="card-t">Add a trip for this day</span>
      </div>
      <div className="card-b">
        <form
          className="inline-form"
          onSubmit={(e) => {
            e.preventDefault();
            setNote("");
            add.mutate(
              { route_id: Number(route), service_date: date },
              {
                onSuccess: (r) => {
                  setRoute("");
                  setNote(r.restored ? "The cancelled trip is back on." : "Trip added.");
                },
              },
            );
          }}
        >
          <div style={{ flex: "1 1 260px", minWidth: 0 }}>
            <Field label="Route">
              <select
                className="sel"
                required
                value={route}
                onChange={(e) => setRoute(e.target.value)}
              >
                <option value="">Choose a route</option>
                {usable.map((r) => (
                  <option key={r.id} value={r.id}>
                    {r.code} {r.name} (
                    {r.direction === "to_school" ? v.toDest.toLowerCase() : v.fromDest.toLowerCase()}
                    {r.shift !== "regular" && `, ${SHIFT[r.shift].toLowerCase()}`})
                  </option>
                ))}
              </select>
            </Field>
          </div>
          <button className="btn btn-primary" type="submit" disabled={add.isPending || !route}>
            Add trip
          </button>
        </form>
        {add.error && <ErrorBanner className="mt8" message={add.error.message} />}
        {note && <ErrorBanner className="mt8" tone="ok" message={note} />}
        <p className="mut fs12 mt8">
          For a half day or an activity, today up to 30 days ahead. The trip takes the route's bus
          and crew as they are now; regular routes get their trips at 00:30 on {v.destLower} days.
        </p>
      </div>
    </section>
  );
}

/** Start today's scheduled trip or end a running one from the portal (M8R.16) — for a bus whose driver doesn't use
 * the app. A bus still running another trip asks first; a failed inspection must be allowed first (API 409). */
function StartEnd({ trip: t }: { trip: Trip }) {
  const start = useStartTrip();
  const end = useEndTrip();
  const running = start.error instanceof TripRunning;
  const [sure, setSure] = useState(false);
  if (t.status === "scheduled" && t.service_date === todayIST()) {
    return (
      <div style={{ display: "grid", gap: 6 }}>
        <div className="row" style={{ gap: 12, flexWrap: "wrap" }}>
          <button
            className="btn btn-primary"
            type="button"
            disabled={start.isPending}
            onClick={() => start.mutate({ id: t.id, version: t.version, endRunning: running })}
          >
            {running ? "Start anyway" : "Start trip now"}
          </button>
          <span className="mut fs12">
            Parents are told the bus has started, as when the driver starts it in the app.
          </span>
        </div>
        {start.error && <ErrorBanner message={start.error.message} />}
      </div>
    );
  }
  if (t.status === "started") {
    return (
      <div style={{ display: "grid", gap: 6 }}>
        <div className="row" style={{ gap: 10, flexWrap: "wrap" }}>
          <button
            className={sure ? "btn btn-danger" : "btn btn-outline"}
            type="button"
            disabled={end.isPending}
            onClick={() => (sure ? end.mutate({ id: t.id, version: t.version }) : setSure(true))}
          >
            {sure ? "Yes, end it" : "End trip now"}
          </button>
          {sure && (
            <button className="btn btn-outline" type="button" onClick={() => setSure(false)}>
              Cancel
            </button>
          )}
          {sure && (
            <span className="mut fs12">
              The trip can't be restarted, and the bus's unit is told it ended.
            </span>
          )}
        </div>
        {end.error && <ErrorBanner message={end.error.message} />}
      </div>
    );
  }
  return null;
}
