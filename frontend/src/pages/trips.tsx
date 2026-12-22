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
import { Field } from "../shell/field";

const STATUS: Record<Trip["status"], string> = {
  scheduled: "Scheduled",
  started: "Running",
  completed: "Done",
  cancelled: "Cancelled",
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
      <h1 className="fs20 b mb12">Trips</h1>
      <div className="row mb12" style={{ gap: 12, flexWrap: "wrap", alignItems: "flex-end" }}>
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
      {canEdit && <AddTrip date={date} />}
      {trips.error && <p role="alert">{trips.error.message}</p>}
      <section className="card">
        <div className="card-h">
          <span className="card-t">{rows.length} trips</span>
        </div>
        <div className="card-b">
          {trips.data && rows.length === 0 ? (
            <p className="mut">No trips this day.</p>
          ) : (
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
                    open={open === t.id}
                    canEdit={canEdit}
                    onToggle={() => setOpen(open === t.id ? null : t.id)}
                  />
                ))}
              </tbody>
            </table>
          )}
        </div>
      </section>
    </>
  );
}

function TripRow({
  trip: t,
  open,
  canEdit,
  onToggle,
}: {
  trip: Trip;
  open: boolean;
  canEdit: boolean;
  onToggle: () => void;
}) {
  const dir = t.route.direction === "to_school" ? "to school" : "from school";
  return (
    <>
      <tr>
        <td className="b">{t.route.planned_start}</td>
        <td>
          <span className="b">{t.route.code}</span> {t.route.name}{" "}
          <span className="mut">
            {dir}
            {SHIFT[t.route.shift] && ` · ${SHIFT[t.route.shift]}`}
          </span>
        </td>
        <td>
          {t.vehicle.label} <span className="mut">{t.vehicle.reg_no}</span>
        </td>
        <td>{t.driver?.name ?? <span className="mut">—</span>}</td>
        <td>
          {STATUS[t.status]}
          {t.cancel_reason && <span className="mut"> · {t.cancel_reason}</span>}
        </td>
        <td>
          <button className="btn btn-sm btn-outline" type="button" onClick={onToggle}>
            {open ? "Close" : "Details"}
          </button>
        </td>
      </tr>
      {open && (
        <tr>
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
    <div style={{ display: "grid", gap: 6 }}>
      <div>
        Attendant: {t.attendant?.name ?? "—"} · Unit: {t.unit_uid ?? "none on the bus"}
      </div>
      {t.started_at && (
        <div>
          Started {formatTime(t.started_at)}
          {t.started_by && ` (${t.started_by.replace("_", " ")})`}
          {t.ended_at && ` · ended ${formatTime(t.ended_at)}`}
          {t.distance_m != null && ` · ${(t.distance_m / 1000).toFixed(1)} km`}
        </div>
      )}
      {t.inspection_ok != null && <div>Inspection: {t.inspection_ok ? "passed" : "failed"}</div>}
      {t.unit_uid && t.started_at && <CabinScans trip={t} />}
      {canEdit && <StartEnd trip={t} />}
      {canEdit && t.status === "scheduled" && (
        <form
          className="row"
          style={{ gap: 12, flexWrap: "wrap", alignItems: "flex-end" }}
          onSubmit={(e) => {
            e.preventDefault();
            cancel.mutate(
              { id: t.id, version: t.version, reason, replaced },
              { onSuccess: () => setReason("") },
            );
          }}
        >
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
          <label className="row" style={{ gap: 6, alignItems: "center" }}>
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
      {cancel.error && <p role="alert">{cancel.error.message}</p>}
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
  if (q.error) return <p role="alert">{q.error.message}</p>;
  const scans = [...(q.data.departure ?? []), ...(q.data.arrived ? [q.data.arrived] : [])];
  const route = q.data.route_students ?? [];
  if (scans.length === 0) return <div className="mut fs12">No cabin scans kept for this trip.</div>;
  return (
    <div style={{ display: "grid", gap: 4 }}>
      {scans.map((s) => {
        const found = s.students ?? [];
        const read = new Set(found.map((x) => x.id));
        const missing = route.filter((x) => !read.has(x.id));
        return (
          <div key={`${s.why}-${s.at}`}>
            <span className="b">{SCAN_WHY[s.why]}</span>{" "}
            <span className="mut">
              {formatTime(s.at)} · {found.length} read
              {s.unknown_cards > 0 && ` · ${s.unknown_cards} unknown card(s)`}
              {!s.known && " · partial scan"}
            </span>
            <div className="fs12">
              {found.map((x) => x.name + (x.on_route ? "" : " (other route)")).join(", ") || "—"}
            </div>
            {s.known && missing.length > 0 && (
              <div className="fs12 mut">Not read: {missing.map((x) => x.name).join(", ")}</div>
            )}
          </div>
        );
      })}
    </div>
  );
}

function AddTrip({ date }: { date: string }) {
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
    <section className="card mb12">
      <div className="card-h">
        <span className="card-t">Add a trip for this day</span>
      </div>
      <div className="card-b">
        <form
          className="row"
          style={{ gap: 12, flexWrap: "wrap", alignItems: "flex-end" }}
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
                  {r.code} {r.name} ({r.direction === "to_school" ? "to school" : "from school"}
                  {r.shift !== "regular" && `, ${SHIFT[r.shift].toLowerCase()}`})
                </option>
              ))}
            </select>
          </Field>
          <button className="btn btn-primary" type="submit" disabled={add.isPending || !route}>
            Add trip
          </button>
        </form>
        {add.error && (
          <p role="alert" className="mt8">
            {add.error.message}
          </p>
        )}
        {note && <p className="mut mt8">{note}</p>}
        <p className="mut fs12 mt8">
          For a half day or an activity, today up to 30 days ahead. The trip takes the route's bus
          and crew as they are now; regular routes get their trips at 00:30 on school days.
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
        <div className="row" style={{ gap: 12, alignItems: "center" }}>
          <button
            className="btn"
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
        {start.error && <p role="alert">{start.error.message}</p>}
      </div>
    );
  }
  if (t.status === "started") {
    return (
      <div style={{ display: "grid", gap: 6 }}>
        <div>
          <button
            className="btn btn-outline"
            type="button"
            disabled={end.isPending}
            onClick={() => (sure ? end.mutate({ id: t.id, version: t.version }) : setSure(true))}
          >
            {sure ? "Yes, end it" : "End trip now"}
          </button>
          {sure && (
            <span className="mut fs12">
              {" "}
              The trip can't be restarted, and the bus's unit is told it ended.
            </span>
          )}
        </div>
        {end.error && <p role="alert">{end.error.message}</p>}
      </div>
    );
  }
  return null;
}
