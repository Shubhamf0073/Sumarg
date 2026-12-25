import { Users } from "lucide-react";
import { useState } from "react";
import { useMe } from "../api/auth";
import { useCampuses } from "../api/campuses";
import {
  type CrewMember,
  type CrewRecordFields,
  useCreateCrewRecord,
  useCrew,
  useUpdateCrewRecord,
} from "../api/crew";
import { daysUntil, formatDate, todayIST } from "../lib/dates";
import { can } from "../lib/perms";
import { Field } from "../shell/field";
import { EmptyState, ErrorBanner, LoadingTable, PageHeader, TableWrap } from "../shell/ui";
import { FleetTabs } from "./fleet";

const STATUS: Record<CrewRecordFields["status"], { label: string; cls: string }> = {
  active: { label: "active", cls: "bd-green" },
  on_leave: { label: "on leave", cls: "bd-orange" },
  left: { label: "left", cls: "bd-gray" },
};

/** Due within this many days → flagged (as vehicle documents, docs/05 §2). */
const DUE_DAYS = 30;

/** "gj01 2011-0012345" → "GJ0120110012345" (the API stores the compact form). */
export function normaliseLicence(s: string): string {
  return s.toUpperCase().replace(/[\s-]/g, "");
}

function ExpiryBadge({ date, today }: { date: string; today: string }) {
  const days = daysUntil(date, today);
  if (days < 0) return <span className="bd bd-red">expired</span>;
  if (days <= DUE_DAYS) return <span className="bd bd-yellow">due in {days} d</span>;
  return null;
}

/** `/fleet/crew`: drivers and attendants with their compliance records. `transport` adds and edits (docs/05 §2). */
export function CrewPage() {
  const me = useMe();
  const crew = useCrew();
  const campuses = useCampuses();
  const [editing, setEditing] = useState<CrewMember | null>(null);
  const perms = new Set(me.data?.permissions ?? []);
  const canEdit = can(perms, "transport") && !me.data?.read_only;
  const today = todayIST();
  const campusName = new Map((campuses.data ?? []).map((c) => [c.id, c.code]));

  return (
    <>
      <FleetTabs />
      <PageHeader
        title="Crew"
        subtitle="Drivers and attendants with licence, police and medical verification dates."
      />
      {editing !== null && (
        <CrewForm
          key={`${editing.user_id}.${editing.record?.version ?? 0}`}
          member={editing}
          onDone={() => setEditing(null)}
        />
      )}
      {crew.error && <ErrorBanner message={crew.error.message} />}
      <section className="card">
        {crew.isPending && !crew.data ? (
          <LoadingTable rows={5} cols={6} />
        ) : crew.data && crew.data.length === 0 ? (
          <EmptyState
            icon={<Users size={22} />}
            title="No drivers or attendants yet"
            description="Add crew accounts in Settings → Users to track their compliance records here."
          />
        ) : (
          <TableWrap>
            <table className="tbl">
              <thead>
                <tr>
                  <th>Name</th>
                  <th>Role</th>
                  <th>Campus</th>
                  <th>Licence</th>
                  <th>Police / medical</th>
                  <th>Status</th>
                  {canEdit && <th />}
                </tr>
              </thead>
              <tbody>
                {crew.data?.map((m) => {
                  const r = m.record;
                  return (
                    <tr key={m.user_id}>
                      <td>
                        <div className="sb6">{m.name}</div>
                        <div className="mut fs12 num">
                          {m.mobile}
                          {!m.user_active && " · login off"}
                        </div>
                      </td>
                      <td style={{ textTransform: "capitalize" }}>{m.role}</td>
                      <td>{m.campus_id == null ? "All" : (campusName.get(m.campus_id) ?? "—")}</td>
                      <td>
                        {!r ? (
                          <span className="bd bd-red">no record</span>
                        ) : r.licence_no ? (
                          <>
                            <div className="m5">{r.licence_no}</div>
                            {r.licence_expiry && (
                              <span className="row mut fs12 nowrap" style={{ gap: 6 }}>
                                to {formatDate(r.licence_expiry)}
                                <ExpiryBadge date={r.licence_expiry} today={today} />
                              </span>
                            )}
                          </>
                        ) : (
                          <span className="mut">—</span>
                        )}
                      </td>
                      <td className="fs12 nowrap">
                        {r ? (
                          <>
                            <div>
                              Police:{" "}
                              {r.police_verified_on ? formatDate(r.police_verified_on) : "—"}
                            </div>
                            <div>
                              Medical:{" "}
                              {r.medical_checked_on ? formatDate(r.medical_checked_on) : "—"}
                            </div>
                          </>
                        ) : (
                          <span className="mut">—</span>
                        )}
                      </td>
                      <td>
                        {r && (
                          <span className={`bd ${STATUS[r.status].cls}`}>
                            {STATUS[r.status].label}
                          </span>
                        )}
                      </td>
                      {canEdit && (
                        <td style={{ textAlign: "right" }}>
                          <button
                            className="btn btn-sm btn-outline"
                            type="button"
                            onClick={() => setEditing(m)}
                          >
                            {r ? "Edit" : "Add record"}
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

/** Optional values: blank → left out (the API stores null). */
function clean(f: CrewRecordFields): CrewRecordFields {
  const out: CrewRecordFields = { ...f };
  if (out.licence_no) out.licence_no = normaliseLicence(out.licence_no);
  for (const k of [
    "licence_no",
    "licence_expiry",
    "badge_no",
    "police_verified_on",
    "medical_checked_on",
  ] as const) {
    if (!out[k]?.trim()) delete out[k];
  }
  return out;
}

function CrewForm({ member, onDone }: { member: CrewMember; onDone: () => void }) {
  const r = member.record;
  const create = useCreateCrewRecord();
  const update = useUpdateCrewRecord(r?.id ?? 0);
  const [f, setF] = useState<CrewRecordFields>(
    r
      ? {
          licence_no: r.licence_no,
          licence_expiry: r.licence_expiry,
          badge_no: r.badge_no,
          police_verified_on: r.police_verified_on,
          medical_checked_on: r.medical_checked_on,
          status: r.status,
        }
      : { status: "active" },
  );
  const save = r ? update : create;
  const set = <K extends keyof CrewRecordFields>(k: K, v: CrewRecordFields[K]) =>
    setF({ ...f, [k]: v });
  const driver = member.role === "driver";

  return (
    <form
      className="card mb16"
      onSubmit={(e) => {
        e.preventDefault();
        const done = { onSuccess: onDone };
        const body = clean(f);
        if (r) update.mutate({ ...body, version: r.version }, done);
        else create.mutate({ ...body, user_id: member.user_id }, done);
      }}
    >
      <div className="card-h">
        <span className="card-t">
          {r ? "Edit" : "Add"} crew record · {member.name} ({member.role})
        </span>
      </div>
      <div className="card-b" style={{ display: "grid", gap: 14 }}>
        <div className="form-grid">
          <Field label={driver ? "Licence no." : "Licence no. (optional)"}>
            <input
              className="inp"
              required={driver}
              placeholder="GJ0120110012345"
              maxLength={30}
              value={f.licence_no ?? ""}
              onChange={(e) => set("licence_no", normaliseLicence(e.target.value))}
              pattern="[A-Z0-9]{6,20}"
            />
          </Field>
          <Field label="Licence expiry">
            <input
              className="inp"
              type="date"
              required={driver}
              value={f.licence_expiry ?? ""}
              onChange={(e) => set("licence_expiry", e.target.value)}
            />
          </Field>
          <Field label="Badge no.">
            <input
              className="inp"
              maxLength={30}
              value={f.badge_no ?? ""}
              onChange={(e) => set("badge_no", e.target.value)}
            />
          </Field>
        </div>
        <div className="form-grid">
          <Field label="Police verified on">
            <input
              className="inp"
              type="date"
              value={f.police_verified_on ?? ""}
              onChange={(e) => set("police_verified_on", e.target.value)}
            />
          </Field>
          <Field label="Medical checked on">
            <input
              className="inp"
              type="date"
              value={f.medical_checked_on ?? ""}
              onChange={(e) => set("medical_checked_on", e.target.value)}
            />
          </Field>
          <Field label="Status">
            <select
              className="sel"
              value={f.status}
              onChange={(e) => set("status", e.target.value as CrewRecordFields["status"])}
            >
              <option value="active">Active</option>
              <option value="on_leave">On leave</option>
              <option value="left">Left</option>
            </select>
          </Field>
        </div>
        {save.error && <ErrorBanner message={save.error.message} />}
        <div className="row" style={{ gap: 8 }}>
          <button className="btn btn-primary" type="submit" disabled={save.isPending}>
            {r ? "Save" : "Add record"}
          </button>
          <button className="btn btn-outline" type="button" onClick={onDone}>
            Cancel
          </button>
        </div>
      </div>
    </form>
  );
}
