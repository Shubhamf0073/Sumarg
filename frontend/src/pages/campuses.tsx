import { Building2, Plus } from "lucide-react";
import { useState } from "react";
import { useMe } from "../api/auth";
import {
  type Campus,
  type CampusFields,
  useCampuses,
  useCreateCampus,
  useUpdateCampus,
} from "../api/campuses";
import { can } from "../lib/perms";
import { Field } from "../shell/field";
import { EmptyState, ErrorBanner, LoadingTable, PageHeader, TableWrap } from "../shell/ui";

const EMPTY: CampusFields = { code: "", name: "", address: "", lat: 0, lon: 0, geofence_m: 150 };

/** `/settings/campuses`: the school's campuses. Only an all-campus owner/admin adds or edits (docs/05 §2). */
export function CampusesPage() {
  const me = useMe();
  const campuses = useCampuses();
  const [editing, setEditing] = useState<Campus | "new" | null>(null);
  const perms = new Set(me.data?.permissions ?? []);
  const canEdit = can(perms, "settings") && me.data?.user?.campus_id == null && !me.data?.read_only;

  return (
    <>
      <PageHeader
        title="Campuses"
        subtitle="Locations and arrival geofence radii for your school."
        actions={
          canEdit &&
          editing === null && (
            <button className="btn btn-primary" type="button" onClick={() => setEditing("new")}>
              <Plus size={16} aria-hidden="true" />
              Add campus
            </button>
          )
        }
      />
      {editing !== null && (
        <CampusForm
          key={editing === "new" ? "new" : `${editing.id}.${editing.version}`}
          campus={editing === "new" ? null : editing}
          onDone={() => setEditing(null)}
        />
      )}
      {campuses.error && <ErrorBanner message={campuses.error.message} />}
      <section className="card">
        {campuses.isPending && !campuses.data ? (
          <LoadingTable rows={3} cols={5} />
        ) : campuses.data && campuses.data.length === 0 ? (
          <EmptyState
            icon={<Building2 size={22} />}
            title="No campuses yet"
            description="Add a campus to organize routes, vehicles and students."
          />
        ) : (
          <TableWrap>
            <table className="tbl">
              <thead>
                <tr>
                  <th>Code</th>
                  <th>Name</th>
                  <th>Address</th>
                  <th>Arrival radius</th>
                  <th>Status</th>
                  {canEdit && <th />}
                </tr>
              </thead>
              <tbody>
                {campuses.data?.map((c) => (
                  <tr key={c.id}>
                    <td className="b m5">{c.code}</td>
                    <td className="sb6">{c.name}</td>
                    <td className="mut">{c.address || "—"}</td>
                    <td className="num nowrap">{c.geofence_m} m</td>
                    <td>
                      <span className={`bd ${c.is_active ? "bd-green" : "bd-gray"}`}>
                        {c.is_active ? "active" : "inactive"}
                      </span>
                    </td>
                    {canEdit && (
                      <td style={{ textAlign: "right" }}>
                        <button
                          className="btn btn-sm btn-outline"
                          type="button"
                          onClick={() => setEditing(c)}
                        >
                          Edit
                        </button>
                      </td>
                    )}
                  </tr>
                ))}
              </tbody>
            </table>
          </TableWrap>
        )}
      </section>
    </>
  );
}

function CampusForm({ campus, onDone }: { campus: Campus | null; onDone: () => void }) {
  const create = useCreateCampus();
  const update = useUpdateCampus(campus?.id ?? 0);
  const [f, setF] = useState<CampusFields>(
    campus
      ? {
          code: campus.code,
          name: campus.name,
          address: campus.address,
          lat: campus.lat,
          lon: campus.lon,
          geofence_m: campus.geofence_m,
        }
      : EMPTY,
  );
  const [active, setActive] = useState(campus?.is_active ?? true);
  const save = campus ? update : create;
  const set = <K extends keyof CampusFields>(k: K, v: CampusFields[K]) => setF({ ...f, [k]: v });

  return (
    <form
      className="card mb16"
      onSubmit={(e) => {
        e.preventDefault();
        const done = { onSuccess: onDone };
        if (campus) update.mutate({ ...f, version: campus.version, is_active: active }, done);
        else create.mutate(f, done);
      }}
    >
      <div className="card-h">
        <span className="card-t">{campus ? `Edit ${campus.code}` : "Add campus"}</span>
      </div>
      <div className="card-b" style={{ display: "grid", gap: 14 }}>
        <div className="form-grid">
          <Field label="Code (A–Z, 0–9)">
            <input
              className="inp"
              required
              pattern="[A-Z0-9]{2,8}"
              maxLength={8}
              value={f.code}
              onChange={(e) => set("code", e.target.value.toUpperCase())}
            />
          </Field>
          <Field label="Name">
            <input
              className="inp"
              required
              maxLength={120}
              value={f.name}
              onChange={(e) => set("name", e.target.value)}
            />
          </Field>
          <Field label="Address">
            <input
              className="inp"
              maxLength={500}
              value={f.address}
              onChange={(e) => set("address", e.target.value)}
            />
          </Field>
        </div>
        <div className="form-grid">
          <Field label="Latitude">
            <input
              className="inp num"
              type="number"
              required
              step="any"
              min={-90}
              max={90}
              value={f.lat}
              onChange={(e) => set("lat", Number(e.target.value))}
            />
          </Field>
          <Field label="Longitude">
            <input
              className="inp num"
              type="number"
              required
              step="any"
              min={-180}
              max={180}
              value={f.lon}
              onChange={(e) => set("lon", Number(e.target.value))}
            />
          </Field>
          <Field label="Arrival radius (m)">
            <input
              className="inp num"
              type="number"
              required
              min={30}
              max={1000}
              value={f.geofence_m}
              onChange={(e) => set("geofence_m", Number(e.target.value))}
            />
          </Field>
          {campus && (
            <label className="chkrow" style={{ alignSelf: "end" }}>
              <input
                type="checkbox"
                checked={active}
                onChange={(e) => setActive(e.target.checked)}
              />
              <span>Active</span>
            </label>
          )}
        </div>
        {campus && campus.code !== f.code && (
          <ErrorBanner
            tone="info"
            message="Use the new code in later onboarding sheets (students, routes, staff)."
          />
        )}
        {save.error && <ErrorBanner message={save.error.message} />}
        <div className="row" style={{ gap: 8 }}>
          <button className="btn btn-primary" type="submit" disabled={save.isPending}>
            {campus ? "Save" : "Add campus"}
          </button>
          <button className="btn btn-outline" type="button" onClick={onDone}>
            Cancel
          </button>
        </div>
      </div>
    </form>
  );
}
