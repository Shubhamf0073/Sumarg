import { Map as MapIcon, Plus } from "lucide-react";
import { useState } from "react";
import { Link } from "react-router";
import { useMe } from "../api/auth";
import { useCampuses } from "../api/campuses";
import { type CrewMember, useCrew } from "../api/crew";
import {
  type Route,
  type RouteFields,
  useCreateRoute,
  useRoutes,
  useUpdateRoute,
} from "../api/routes";
import { useVehicles } from "../api/vehicles";
import { daysUntil, todayIST } from "../lib/dates";
import { can } from "../lib/perms";
import { useVocab } from "../lib/vocab";
import { Field } from "../shell/field";
import { EmptyState, ErrorBanner, LoadingTable, PageHeader, TableWrap } from "../shell/ui";

export const DIRECTION: Record<RouteFields["direction"], string> = {
  to_school: "to school",
  from_school: "from school",
};

const SHIFT: Record<RouteFields["shift"], string> = {
  regular: "regular",
  half_day: "half day",
  activity: "activity",
};

/** "r 01" → "R01"; the API takes A–Z, 0–9 and hyphens. */
function normaliseCode(s: string): string {
  return s.toUpperCase().replace(/[^A-Z0-9-]/g, "");
}

function km(m: number | null | undefined): string {
  return m == null ? "—" : `${(m / 1000).toFixed(1)} km`;
}

/** A driver without a licence on record, or with an expired one: flagged only (docs/09 V15). */
function licenceFlag(c: CrewMember | undefined, today: string): string | null {
  if (c?.record?.kind !== "driver") return null;
  const exp = c.record.licence_expiry;
  if (!exp) return "no licence";
  return daysUntil(exp, today) < 0 ? "licence expired" : null;
}

/** `/routes`: the school's routes; `transport` adds and edits them, and opens a route's stops on the map. */
export function RoutesPage() {
  const me = useMe();
  const v = useVocab();
  const routes = useRoutes();
  const campuses = useCampuses();
  const vehicles = useVehicles();
  const crew = useCrew();
  const [editing, setEditing] = useState<Route | "new" | null>(null);
  const perms = new Set(me.data?.permissions ?? []);
  const canEdit = can(perms, "transport") && !me.data?.read_only;
  const today = todayIST();
  const campusCode = new Map((campuses.data ?? []).map((c) => [c.id, c.code]));
  const busLabel = new Map((vehicles.data ?? []).map((v) => [v.id, v.reg_no]));
  const crewByRecord = new Map(
    (crew.data ?? []).filter((c) => c.record).map((c) => [c.record?.id ?? 0, c]),
  );

  return (
    <>
      <PageHeader
        title="Routes"
        subtitle="Configure routes, vehicle/crew assignments and ordered stops."
        actions={
          canEdit &&
          editing === null && (
            <button className="btn btn-primary" type="button" onClick={() => setEditing("new")}>
              <Plus size={16} aria-hidden="true" />
              Add route
            </button>
          )
        }
      />
      {editing !== null && (
        <RouteForm
          key={editing === "new" ? "new" : `${editing.id}.${editing.version}`}
          route={editing === "new" ? null : editing}
          onDone={() => setEditing(null)}
        />
      )}
      {routes.error && <ErrorBanner message={routes.error.message} />}
      <section className="card">
        {routes.isPending && !routes.data ? (
          <LoadingTable rows={5} cols={8} />
        ) : routes.data && routes.data.length === 0 ? (
          <EmptyState
            icon={<MapIcon size={22} />}
            title="No routes yet"
            description="Create a morning or afternoon route to start placing stops."
          />
        ) : (
          <TableWrap>
            <table className="tbl">
              <thead>
                <tr>
                  <th>Route</th>
                  <th>Direction</th>
                  <th>Start</th>
                  <th>Stops</th>
                  <th>Distance</th>
                  <th>Bus</th>
                  <th>Driver</th>
                  <th>Campus</th>
                  <th />
                </tr>
              </thead>
              <tbody>
                {routes.data?.map((r) => {
                  const driver = r.driver_crew_id ? crewByRecord.get(r.driver_crew_id) : undefined;
                  const flag = licenceFlag(driver, today);
                  return (
                    <tr key={r.id}>
                      <td>
                        <div className="b">{r.code}</div>
                        <div className="mut fs12">
                          {r.name}
                          {!r.is_active && " · inactive"}
                        </div>
                      </td>
                      <td className="nowrap">
                        {r.direction === "to_school"
                          ? v.toDest.toLowerCase()
                          : v.fromDest.toLowerCase()}
                        {r.shift !== "regular" && <div className="mut fs12">{SHIFT[r.shift]}</div>}
                      </td>
                      <td className="num nowrap">{r.planned_start}</td>
                      <td className="num nowrap">
                        {r.stop_count}
                        {r.stop_count > 0 && !r.has_path && (
                          <span className="bd bd-yellow" style={{ marginLeft: 6 }}>
                            no path
                          </span>
                        )}
                      </td>
                      <td className="num nowrap">{km(r.distance_m)}</td>
                      <td className="m5 nowrap">
                        {r.vehicle_id ? (busLabel.get(r.vehicle_id) ?? "—") : "—"}
                      </td>
                      <td>
                        <div className="row" style={{ gap: 6, flexWrap: "wrap" }}>
                          <span>{driver?.name ?? "—"}</span>
                          {flag && <span className="bd bd-red">{flag}</span>}
                        </div>
                      </td>
                      <td>{campusCode.get(r.campus_id) ?? "—"}</td>
                      <td>
                        <div className="row nowrap" style={{ gap: 6, justifyContent: "flex-end" }}>
                          <Link className="btn btn-sm btn-outline" to={`/routes/${r.id}`}>
                            Stops
                          </Link>
                          {canEdit && (
                            <button
                              className="btn btn-sm btn-outline"
                              type="button"
                              onClick={() => setEditing(r)}
                            >
                              Edit
                            </button>
                          )}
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
    </>
  );
}

function fieldsOf(r: Route): RouteFields {
  const {
    id: _id,
    version: _v,
    created_at: _c,
    stop_count: _s,
    distance_m: _d,
    has_path: _h,
    ...f
  } = r;
  return f;
}

/** Ids not chosen → left out (the API stores null). */
function clean(f: RouteFields): RouteFields {
  const out: RouteFields = { ...f, code: normaliseCode(f.code), name: f.name.trim() };
  for (const k of ["vehicle_id", "driver_crew_id", "attendant_crew_id"] as const) {
    if (!out[k]) delete out[k];
  }
  return out;
}

function RouteForm({ route, onDone }: { route: Route | null; onDone: () => void }) {
  const me = useMe();
  const v = useVocab();
  const campuses = useCampuses();
  const vehicles = useVehicles();
  const crew = useCrew();
  const create = useCreateRoute();
  const update = useUpdateRoute(route?.id ?? 0);
  const ownCampus = me.data?.user?.campus_id ?? null;
  const [f, setF] = useState<RouteFields>(
    route
      ? fieldsOf(route)
      : {
          campus_id: ownCampus ?? 0,
          code: "",
          name: "",
          direction: "to_school",
          shift: "regular",
          planned_start: "07:00",
          is_active: true,
        },
  );
  const save = route ? update : create;
  const set = <K extends keyof RouteFields>(k: K, v: RouteFields[K]) => setF({ ...f, [k]: v });
  const campusChoices = (campuses.data ?? []).filter(
    (c) => (c.is_active || c.id === route?.campus_id) && (ownCampus == null || c.id === ownCampus),
  );
  // Only what the server accepts: on the route's campus (crew with no campus serve any), active, the right kind;
  // plus whatever the route already has, so the select shows it.
  const buses = (vehicles.data ?? []).filter(
    (v) => v.campus_id === f.campus_id && (v.status === "active" || v.id === route?.vehicle_id),
  );
  const crewFor = (kind: "driver" | "attendant", current?: number) =>
    (crew.data ?? []).filter(
      (c) =>
        c.record &&
        c.record.kind === kind &&
        (c.campus_id == null || c.campus_id === f.campus_id) &&
        ((c.record.status === "active" && c.user_active) || c.record.id === current),
    );
  const idSelect = (
    label: string,
    k: "vehicle_id" | "driver_crew_id" | "attendant_crew_id",
    opts: { id: number; label: string }[],
  ) => (
    <Field label={label}>
      <select
        className="sel"
        value={f[k] ?? ""}
        onChange={(e) => set(k, e.target.value ? Number(e.target.value) : undefined)}
      >
        <option value="">not assigned</option>
        {opts.map((o) => (
          <option key={o.id} value={o.id}>
            {o.label}
          </option>
        ))}
      </select>
    </Field>
  );

  return (
    <form
      className="card mb16"
      onSubmit={(e) => {
        e.preventDefault();
        const done = { onSuccess: onDone };
        const body = clean(f);
        if (route) update.mutate({ ...body, version: route.version }, done);
        else create.mutate(body, done);
      }}
    >
      <div className="card-h">
        <span className="card-t">{route ? `Edit ${route.code}` : "Add route"}</span>
      </div>
      <div className="card-b" style={{ display: "grid", gap: 14 }}>
        <div className="form-grid">
          <Field label="Code">
            <input
              className="inp"
              required
              placeholder="R-01"
              maxLength={12}
              value={f.code}
              onChange={(e) => set("code", normaliseCode(e.target.value))}
              pattern="[A-Z0-9\-]{2,12}"
            />
          </Field>
          <Field label="Name">
            <input
              className="inp"
              required
              maxLength={80}
              placeholder="Sargasan – Infocity"
              value={f.name}
              onChange={(e) => set("name", e.target.value)}
            />
          </Field>
          <Field label="Direction">
            <select
              className="sel"
              value={f.direction}
              onChange={(e) => set("direction", e.target.value as RouteFields["direction"])}
            >
              <option value="to_school">{v.toDest} (morning)</option>
              <option value="from_school">{v.fromDest} (afternoon)</option>
            </select>
          </Field>
          <Field label="Shift">
            <select
              className="sel"
              value={f.shift}
              onChange={(e) => set("shift", e.target.value as RouteFields["shift"])}
            >
              <option value="regular">Regular</option>
              <option value="half_day">Half day</option>
              <option value="activity">Activity</option>
            </select>
          </Field>
          <Field label="Start (IST)">
            <input
              className="inp num"
              type="time"
              required
              value={f.planned_start}
              onChange={(e) => set("planned_start", e.target.value.slice(0, 5))}
            />
          </Field>
          <Field label="Campus">
            <select
              className="sel"
              required
              value={f.campus_id || ""}
              onChange={(e) => set("campus_id", Number(e.target.value))}
            >
              <option value="">—</option>
              {campusChoices.map((c) => (
                <option key={c.id} value={c.id}>
                  {c.code} · {c.name}
                  {c.is_active ? "" : " (inactive)"}
                </option>
              ))}
            </select>
          </Field>
        </div>
        <div className="form-grid">
          {idSelect(
            "Bus",
            "vehicle_id",
            buses.map((v) => ({ id: v.id, label: `${v.reg_no} · ${v.label}` })),
          )}
          {idSelect(
            "Driver",
            "driver_crew_id",
            crewFor("driver", route?.driver_crew_id).map((c) => ({
              id: c.record?.id ?? 0,
              label: c.name,
            })),
          )}
          {idSelect(
            "Attendant",
            "attendant_crew_id",
            crewFor("attendant", route?.attendant_crew_id).map((c) => ({
              id: c.record?.id ?? 0,
              label: c.name,
            })),
          )}
          <Field label="Status">
            <select
              className="sel"
              value={f.is_active ? "1" : "0"}
              onChange={(e) => set("is_active", e.target.value === "1")}
            >
              <option value="1">Active</option>
              <option value="0">Inactive</option>
            </select>
          </Field>
        </div>
        {route && (route.campus_id !== f.campus_id || route.direction !== f.direction) && (
          <ErrorBanner
            tone="warn"
            message="A new campus or direction clears the stored path; save the stops again to recompute it."
          />
        )}
        {save.error && <ErrorBanner message={save.error.message} />}
        <div className="row" style={{ gap: 8 }}>
          <button className="btn btn-primary" type="submit" disabled={save.isPending}>
            {route ? "Save" : "Add route"}
          </button>
          <button className="btn btn-outline" type="button" onClick={onDone}>
            Cancel
          </button>
        </div>
      </div>
    </form>
  );
}
