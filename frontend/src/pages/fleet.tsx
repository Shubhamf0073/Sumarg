import { Bus, Plus } from "lucide-react";
import { useState } from "react";
import { NavLink } from "react-router";
import { useMe } from "../api/auth";
import { useCampuses } from "../api/campuses";
import {
  useCreateVehicle,
  useUpdateVehicle,
  useVehicles,
  type Vehicle,
  type VehicleFields,
} from "../api/vehicles";
import { daysUntil, formatDate, todayIST } from "../lib/dates";
import { can } from "../lib/perms";
import { Field } from "../shell/field";
import { EmptyState, ErrorBanner, LoadingTable, PageHeader, TableWrap } from "../shell/ui";

const STATUS: Record<VehicleFields["status"], { label: string; cls: string }> = {
  active: { label: "active", cls: "bd-green" },
  off_road: { label: "off road", cls: "bd-orange" },
  retired: { label: "retired", cls: "bd-gray" },
};

const DOCS = [
  ["fitness_expiry", "Fitness"],
  ["insurance_expiry", "Insurance"],
  ["permit_expiry", "Permit"],
  ["puc_expiry", "PUC"],
] as const;

/** Due within this many days → flagged. */
const DUE_DAYS = 30;

/** "GJ 01 ab-1234" → "GJ01AB1234" (the API takes the compact form). */
export function normaliseReg(s: string): string {
  return s.toUpperCase().replace(/[\s-]/g, "");
}

/** The vehicle's document that expires first, if any. */
function soonestDoc(v: Vehicle): { label: string; date: string } | null {
  let best: { label: string; date: string } | null = null;
  for (const [k, label] of DOCS) {
    const d = v[k];
    if (d && (!best || d < best.date)) best = { label, date: d };
  }
  return best;
}

function DocBadge({ date, today }: { date: string; today: string }) {
  const days = daysUntil(date, today);
  if (days < 0) return <span className="bd bd-red">expired</span>;
  if (days <= DUE_DAYS) return <span className="bd bd-yellow">due in {days} d</span>;
  return null;
}

/** Fleet → Vehicles | Crew. */
export function FleetTabs() {
  const cls = ({ isActive }: { isActive: boolean }) => (isActive ? "tab on" : "tab");
  return (
    <nav className="tabs mb16" aria-label="Fleet sections">
      <NavLink to="/fleet" end className={cls}>
        Vehicles
      </NavLink>
      <NavLink to="/fleet/crew" className={cls}>
        Crew
      </NavLink>
    </nav>
  );
}

/** `/fleet`: the school's buses with their document expiries. `transport` adds and edits (docs/05 §2). */
export function FleetPage() {
  const me = useMe();
  const vehicles = useVehicles();
  const campuses = useCampuses();
  const [editing, setEditing] = useState<Vehicle | "new" | null>(null);
  const perms = new Set(me.data?.permissions ?? []);
  const canEdit = can(perms, "transport") && !me.data?.read_only;
  const today = todayIST();
  const campusName = new Map((campuses.data ?? []).map((c) => [c.id, c.code]));

  return (
    <>
      <FleetTabs />
      <PageHeader
        title="Vehicles"
        subtitle="Manage school buses and track fitness, insurance, permit and PUC expiries."
        actions={
          canEdit &&
          editing === null && (
            <button className="btn btn-primary" type="button" onClick={() => setEditing("new")}>
              <Plus size={16} aria-hidden="true" />
              Add vehicle
            </button>
          )
        }
      />
      {editing !== null && (
        <VehicleForm
          key={editing === "new" ? "new" : `${editing.id}.${editing.version}`}
          vehicle={editing === "new" ? null : editing}
          onDone={() => setEditing(null)}
        />
      )}
      {vehicles.error && <ErrorBanner message={vehicles.error.message} />}
      <section className="card">
        {vehicles.isPending && !vehicles.data ? (
          <LoadingTable rows={5} cols={6} />
        ) : vehicles.data && vehicles.data.length === 0 ? (
          <EmptyState
            icon={<Bus size={22} />}
            title="No vehicles yet"
            description="Add a bus to assign it to routes and track compliance dates."
          />
        ) : (
          <TableWrap>
            <table className="tbl">
              <thead>
                <tr>
                  <th>Registration</th>
                  <th>Vehicle</th>
                  <th>Seats</th>
                  <th>Campus</th>
                  <th>Next document expiry</th>
                  <th>Status</th>
                  {canEdit && <th />}
                </tr>
              </thead>
              <tbody>
                {vehicles.data?.map((v) => {
                  const doc = soonestDoc(v);
                  return (
                    <tr key={v.id}>
                      <td className="b m5 nowrap">{v.reg_no}</td>
                      <td>
                        <div className="sb6">{v.label}</div>
                        <div className="mut fs12">
                          {v.make_model || "—"}
                          {v.ownership === "contractor" && ` · ${v.contractor_name}`}
                        </div>
                      </td>
                      <td className="num">{v.seats}</td>
                      <td>{campusName.get(v.campus_id) ?? "—"}</td>
                      <td>
                        {doc ? (
                          <span className="row nowrap" style={{ gap: 6 }}>
                            <span>
                              {doc.label} {formatDate(doc.date)}
                            </span>
                            <DocBadge date={doc.date} today={today} />
                          </span>
                        ) : (
                          <span className="mut">none entered</span>
                        )}
                      </td>
                      <td>
                        <span className={`bd ${STATUS[v.status].cls}`}>
                          {STATUS[v.status].label}
                        </span>
                      </td>
                      {canEdit && (
                        <td style={{ textAlign: "right" }}>
                          <button
                            className="btn btn-sm btn-outline"
                            type="button"
                            onClick={() => setEditing(v)}
                          >
                            Edit
                          </button>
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
    </>
  );
}

function fieldsOf(v: Vehicle): VehicleFields {
  const { id: _id, version: _v, created_at: _c, ...f } = v;
  return f;
}

/** Optional values: blank → left out (the API stores null). */
function clean(f: VehicleFields): VehicleFields {
  const out: VehicleFields = { ...f, reg_no: normaliseReg(f.reg_no) };
  for (const k of ["contractor_name", "vltd_vendor", ...DOCS.map(([k]) => k)] as const) {
    if (!out[k]?.trim()) delete out[k];
  }
  if (out.ownership === "school") delete out.contractor_name;
  return out;
}

function VehicleForm({ vehicle, onDone }: { vehicle: Vehicle | null; onDone: () => void }) {
  const me = useMe();
  const campuses = useCampuses();
  const create = useCreateVehicle();
  const update = useUpdateVehicle(vehicle?.id ?? 0);
  const ownCampus = me.data?.user?.campus_id ?? null;
  const choices = (campuses.data ?? []).filter(
    (c) =>
      (c.is_active || c.id === vehicle?.campus_id) && (ownCampus == null || c.id === ownCampus),
  );
  const [f, setF] = useState<VehicleFields>(
    vehicle
      ? fieldsOf(vehicle)
      : {
          campus_id: ownCampus ?? 0,
          reg_no: "",
          label: "",
          make_model: "",
          seats: 40,
          ownership: "school",
          status: "active",
        },
  );
  const save = vehicle ? update : create;
  const set = <K extends keyof VehicleFields>(k: K, v: VehicleFields[K]) => setF({ ...f, [k]: v });

  return (
    <form
      className="card mb16"
      onSubmit={(e) => {
        e.preventDefault();
        const done = { onSuccess: onDone };
        const body = clean(f);
        if (vehicle) update.mutate({ ...body, version: vehicle.version }, done);
        else create.mutate(body, done);
      }}
    >
      <div className="card-h">
        <span className="card-t">{vehicle ? `Edit ${vehicle.reg_no}` : "Add vehicle"}</span>
      </div>
      <div className="card-b" style={{ display: "grid", gap: 14 }}>
        <div className="form-grid">
          <Field label="Registration no.">
            <input
              className="inp"
              required
              placeholder="GJ01AB1234"
              maxLength={16}
              value={f.reg_no}
              onChange={(e) => set("reg_no", normaliseReg(e.target.value))}
              pattern="[A-Z]{2}[0-9]{1,2}[A-Z]{0,3}[0-9]{1,4}"
            />
          </Field>
          <Field label="Label">
            <input
              className="inp"
              required
              placeholder="Bus 12"
              maxLength={60}
              value={f.label}
              onChange={(e) => set("label", e.target.value)}
            />
          </Field>
          <Field label="Make / model">
            <input
              className="inp"
              maxLength={120}
              value={f.make_model}
              onChange={(e) => set("make_model", e.target.value)}
            />
          </Field>
          <Field label="Seats">
            <input
              className="inp num"
              type="number"
              required
              min={4}
              max={80}
              value={f.seats}
              onChange={(e) => set("seats", Number(e.target.value))}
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
              {choices.map((c) => (
                <option key={c.id} value={c.id}>
                  {c.code} · {c.name}
                  {c.is_active ? "" : " (inactive)"}
                </option>
              ))}
            </select>
          </Field>
        </div>
        <div className="form-grid">
          <Field label="Owned by">
            <select
              className="sel"
              value={f.ownership}
              onChange={(e) => set("ownership", e.target.value as VehicleFields["ownership"])}
            >
              <option value="school">School</option>
              <option value="contractor">Contractor</option>
            </select>
          </Field>
          {f.ownership === "contractor" && (
            <Field label="Contractor">
              <input
                className="inp"
                required
                maxLength={120}
                value={f.contractor_name ?? ""}
                onChange={(e) => set("contractor_name", e.target.value)}
              />
            </Field>
          )}
          <Field label="AIS-140 tracker vendor">
            <input
              className="inp"
              maxLength={120}
              value={f.vltd_vendor ?? ""}
              onChange={(e) => set("vltd_vendor", e.target.value)}
            />
          </Field>
          <Field label="Status">
            <select
              className="sel"
              value={f.status}
              onChange={(e) => set("status", e.target.value as VehicleFields["status"])}
            >
              <option value="active">Active</option>
              <option value="off_road">Off road</option>
              <option value="retired">Retired</option>
            </select>
          </Field>
        </div>
        <div className="form-grid">
          {DOCS.map(([k, label]) => (
            <Field key={k} label={`${label} expiry`}>
              <input
                className="inp"
                type="date"
                value={f[k] ?? ""}
                onChange={(e) => set(k, e.target.value)}
              />
            </Field>
          ))}
        </div>
        {save.error && <ErrorBanner message={save.error.message} />}
        <div className="row" style={{ gap: 8 }}>
          <button className="btn btn-primary" type="submit" disabled={save.isPending}>
            {vehicle ? "Save" : "Add vehicle"}
          </button>
          <button className="btn btn-outline" type="button" onClick={onDone}>
            Cancel
          </button>
        </div>
      </div>
    </form>
  );
}
