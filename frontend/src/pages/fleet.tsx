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
import { useVocab } from "../lib/vocab";
import { Field } from "../shell/field";
import {
  InspectorKV,
  InspectorSection,
  type InspectorTabDef,
  SplitWorkspace,
  useInspector,
} from "../shell/inspector";
import { EmptyState, ErrorBanner, LoadingTable, PageHeader, TableWrap } from "../shell/ui";

const INSPECTOR_TABS = ["details", "compliance", "edit"] as const;
type VehicleTab = (typeof INSPECTOR_TABS)[number];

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

function flaggedDocCount(v: Vehicle, today: string): number {
  let count = 0;
  for (const [k] of DOCS) {
    const d = v[k];
    if (d && daysUntil(d, today) <= DUE_DAYS) count += 1;
  }
  return count;
}

function DocBadge({ date, today }: { date: string; today: string }) {
  const days = daysUntil(date, today);
  if (days < 0) return <span className="bd bd-red num">expired</span>;
  if (days <= DUE_DAYS) return <span className="bd bd-yellow num">due in {days} d</span>;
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
  const vocab = useVocab();
  const vehicles = useVehicles();
  const campuses = useCampuses();
  const [adding, setAdding] = useState(false);
  const { inspectId, activeTab, openInspector, setTab, closeInspector } = useInspector(
    INSPECTOR_TABS,
    "details",
  );
  const perms = new Set(me.data?.permissions ?? []);
  const canEdit = can(perms, "transport") && !me.data?.read_only;
  const today = todayIST();
  const campusName = new Map((campuses.data ?? []).map((c) => [c.id, c.code]));
  const campusLabel = new Map((campuses.data ?? []).map((c) => [c.id, `${c.code} · ${c.name}`]));

  const selected =
    inspectId != null ? (vehicles.data?.find((v) => v.id === inspectId) ?? null) : null;
  const effectiveTab: VehicleTab = !canEdit && activeTab === "edit" ? "details" : activeTab;
  const flaggedCount = selected ? flaggedDocCount(selected, today) : 0;

  const inspectorTabs: InspectorTabDef<VehicleTab>[] = [
    { key: "details", label: "Details" },
    { key: "compliance", label: "Compliance", count: flaggedCount > 0 ? flaggedCount : undefined },
    ...(canEdit ? ([{ key: "edit", label: "Edit" }] as const) : []),
  ];

  const inspectorBody = (() => {
    if (inspectId == null) return null;
    if (vehicles.isPending && !vehicles.data) {
      return (
        <InspectorSection>
          <LoadingTable rows={3} cols={2} />
        </InspectorSection>
      );
    }
    if (!selected) {
      return (
        <InspectorSection>
          <p className="mut fs13">Vehicle not found or outside your campus scope.</p>
        </InspectorSection>
      );
    }
    if (effectiveTab === "compliance") {
      return (
        <InspectorSection title="Document compliance (30-day window)">
          <div style={{ display: "grid" }}>
            {DOCS.map(([k, label], idx) => {
              const date = selected[k];
              const days = date ? daysUntil(date, today) : null;
              return (
                <div
                  key={k}
                  style={{
                    display: "flex",
                    alignItems: "center",
                    justifyContent: "space-between",
                    gap: 12,
                    padding: "10px 0",
                    borderTop: idx === 0 ? 0 : "1px solid var(--line)",
                  }}
                >
                  <div>
                    <div className="sb6 fs13">{label}</div>
                    <div className="mut fs12 num">{date ? formatDate(date) : "Not recorded"}</div>
                  </div>
                  <div style={{ textAlign: "right" }} className="fs12">
                    {days == null ? (
                      <span className="mut">Not recorded</span>
                    ) : days < 0 ? (
                      <span className="c-red b num">Expired {Math.abs(days)} d ago</span>
                    ) : days <= DUE_DAYS ? (
                      <span className="c-orange b num">Due in {days} d</span>
                    ) : (
                      <span className="c-green num">
                        On file <span className="mut">· {days} d</span>
                      </span>
                    )}
                  </div>
                </div>
              );
            })}
          </div>
        </InspectorSection>
      );
    }
    if (effectiveTab === "edit" && canEdit) {
      return (
        <InspectorSection title="Edit vehicle">
          <VehicleForm
            key={`${selected.id}.${selected.version}`}
            vehicle={selected}
            bare
            onDone={() => setTab("details")}
          />
        </InspectorSection>
      );
    }
    return (
      <>
        <InspectorSection title="Vehicle profile">
          <InspectorKV
            items={[
              { label: "Label", value: selected.label },
              { label: "Registration", value: selected.reg_no, mono: true },
              { label: "Campus", value: campusLabel.get(selected.campus_id) ?? "—" },
              { label: "Seats", value: selected.seats, mono: true },
              {
                label: "Status",
                value: (
                  <span className={`bd ${STATUS[selected.status].cls}`}>
                    {STATUS[selected.status].label}
                  </span>
                ),
              },
              {
                label: "Ownership",
                value:
                  selected.ownership === "contractor"
                    ? selected.contractor_name
                      ? `Contractor · ${selected.contractor_name}`
                      : "Contractor"
                    : vocab.dest,
              },
              { label: "Make / model", value: selected.make_model || "—" },
              ...(selected.vltd_vendor
                ? [{ label: "AIS-140 tracker vendor", value: selected.vltd_vendor }]
                : []),
            ]}
          />
        </InspectorSection>
        {(canEdit || flaggedCount > 0) && (
          <InspectorSection title="Quick actions">
            <div className="row" style={{ gap: 8, flexWrap: "wrap" }}>
              {canEdit && (
                <button
                  className="btn btn-sm btn-primary"
                  type="button"
                  onClick={() => setTab("edit")}
                >
                  Edit vehicle
                </button>
              )}
              {flaggedCount > 0 && (
                <button
                  className="btn btn-sm btn-outline"
                  type="button"
                  onClick={() => setTab("compliance")}
                >
                  Review compliance ({flaggedCount})
                </button>
              )}
            </div>
          </InspectorSection>
        )}
      </>
    );
  })();

  return (
    <>
      <FleetTabs />
      <PageHeader
        title="Vehicles"
        subtitle={`Track ${vocab.destLower} buses and fitness, insurance, permit and PUC expiries.`}
        actions={
          canEdit &&
          !adding && (
            <button className="btn btn-primary" type="button" onClick={() => setAdding(true)}>
              <Plus size={16} aria-hidden="true" />
              Add vehicle
            </button>
          )
        }
      />
      {adding && (
        <VehicleForm
          key="new"
          vehicle={null}
          onDone={() => setAdding(false)}
          onSaved={(created) => {
            setAdding(false);
            openInspector(created.id, "details");
          }}
        />
      )}
      {vehicles.error && <ErrorBanner message={vehicles.error.message} />}
      <SplitWorkspace
        open={inspectId != null}
        onClose={closeInspector}
        title={selected ? <span className="num">{selected.reg_no}</span> : "Vehicle"}
        subtitle={
          selected
            ? `${selected.label} · ${campusName.get(selected.campus_id) ?? "—"}`
            : undefined
        }
        badge={
          selected ? (
            <span className={`bd ${STATUS[selected.status].cls}`}>
              {STATUS[selected.status].label}
            </span>
          ) : undefined
        }
        tabs={selected ? inspectorTabs : undefined}
        activeTab={effectiveTab}
        onTabChange={setTab}
        inspector={inspectorBody}
        ariaLabel="Vehicle inspector"
      >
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
                    const isSelected = inspectId === v.id;
                    return (
                      <tr
                        key={v.id}
                        className={isSelected ? "tr-selectable tr-selected" : "tr-selectable"}
                        aria-current={isSelected ? "true" : undefined}
                        tabIndex={0}
                        onClick={() => openInspector(v.id)}
                        onKeyDown={(e) => {
                          if (e.target !== e.currentTarget) return;
                          if (e.key === "Enter" || e.key === " ") {
                            e.preventDefault();
                            openInspector(v.id);
                          }
                        }}
                      >
                        <td className="b m5 num nowrap">{v.reg_no}</td>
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
                              <span className="num">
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
                              onClick={(e) => {
                                e.stopPropagation();
                                openInspector(v.id, "edit");
                              }}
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
      </SplitWorkspace>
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

function VehicleForm({
  vehicle,
  bare = false,
  onDone,
  onSaved,
}: {
  vehicle: Vehicle | null;
  bare?: boolean;
  onDone: () => void;
  onSaved?: (v: Vehicle) => void;
}) {
  const me = useMe();
  const vocab = useVocab();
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

  const gridStyle = bare ? { gridTemplateColumns: "repeat(auto-fit, minmax(160px, 1fr))" } : undefined;
  const fields = (
    <>
      <div className="form-grid" style={gridStyle}>
        <Field label="Registration no.">
          <input
            className="inp num"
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
      <div className="form-grid" style={gridStyle}>
        <Field label="Owned by">
          <select
            className="sel"
            value={f.ownership}
            onChange={(e) => set("ownership", e.target.value as VehicleFields["ownership"])}
          >
            <option value="school">{vocab.dest}</option>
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
      <div className="form-grid" style={gridStyle}>
        {DOCS.map(([k, label]) => (
          <Field key={k} label={`${label} expiry`}>
            <input
              className="inp num"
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
    </>
  );

  const onSubmit = (e: React.FormEvent) => {
    e.preventDefault();
    const opts = { onSuccess: (saved: Vehicle) => (onSaved ? onSaved(saved) : onDone()) };
    const body = clean(f);
    if (vehicle) update.mutate({ ...body, version: vehicle.version }, opts);
    else create.mutate(body, opts);
  };

  if (bare) {
    return (
      <form style={{ display: "grid", gap: 14 }} onSubmit={onSubmit}>
        {fields}
      </form>
    );
  }

  return (
    <form className="card mb16" onSubmit={onSubmit}>
      <div className="card-h">
        <span className="card-t">{vehicle ? `Edit ${vehicle.reg_no}` : "Add vehicle"}</span>
      </div>
      <div className="card-b" style={{ display: "grid", gap: 14 }}>
        {fields}
      </div>
    </form>
  );
}
