import { useState } from "react";
import { Link } from "react-router";
import { useMe } from "../api/auth";
import {
  GuardianExists,
  type GuardianListItem,
  type GuardianUpdate,
  type StudentGuardianIn,
  useGuardians,
  useInviteGuardian,
  useSetStudentGuardians,
  useStudentGuardians,
  useUpdateGuardian,
} from "../api/guardians";
import { can } from "../lib/perms";
import { Field } from "../shell/field";

const LANGUAGES = [
  ["en", "English"],
  ["gu", "Gujarati"],
  ["hi", "Hindi"],
] as const;

const RELATIONS = ["mother", "father", "guardian", "grandparent", "sibling", "other"] as const;

const MOBILE = /^[6-9][0-9]{9}$/;

/** `/guardians`: the school's parents and pickup persons. `transport` edits (docs/05 §2); links are set per student. */
export function GuardiansPage() {
  const me = useMe();
  const [q, setQ] = useState("");
  const guardians = useGuardians(q);
  const [editing, setEditing] = useState<GuardianListItem | null>(null);
  const perms = new Set(me.data?.permissions ?? []);
  const canEdit = can(perms, "transport") && !me.data?.read_only;
  const rows = guardians.data?.pages.flatMap((p) => p.items) ?? [];

  return (
    <>
      <div className="row" style={{ alignItems: "center", marginBottom: 16 }}>
        <h1 className="fs20 b">Guardians</h1>
        <span className="sp" />
        <Link className="btn btn-sm btn-outline" to="/guardians/qr">
          School QR code
        </Link>
      </div>
      <p className="mut mb12">
        Guardians are added from a student (Students → Guardians). Here you correct a name, mobile
        or language, or switch off someone's app access.
      </p>
      {editing && (
        <GuardianForm
          key={`${editing.id}.${editing.version}`}
          guardian={editing}
          onDone={() => setEditing(null)}
        />
      )}
      <div className="row mb12">
        <input
          className="inp"
          type="search"
          placeholder="Name or mobile"
          maxLength={60}
          value={q}
          onChange={(e) => setQ(e.target.value)}
        />
      </div>
      {guardians.error && <p role="alert">{guardians.error.message}</p>}
      {guardians.data && (
        <section className="card">
          <table className="tbl">
            <thead>
              <tr>
                <th>Name</th>
                <th>Mobile</th>
                <th>Language</th>
                <th>Children</th>
                <th>App</th>
                {canEdit && <th />}
              </tr>
            </thead>
            <tbody>
              {rows.length === 0 && (
                <tr>
                  <td colSpan={canEdit ? 6 : 5} className="mut">
                    No guardians{q.trim() ? " match" : " yet"}.
                  </td>
                </tr>
              )}
              {rows.map((g) => (
                <tr key={g.id}>
                  <td className="b">{g.name}</td>
                  <td>{g.mobile}</td>
                  <td>{LANGUAGES.find(([k]) => k === g.language)?.[1] ?? g.language}</td>
                  <td>{g.children}</td>
                  <td>
                    {g.app_enabled ? (
                      <span className="bd bd-green">on</span>
                    ) : (
                      <span className="bd bd-gray">off</span>
                    )}
                  </td>
                  {canEdit && (
                    <td style={{ whiteSpace: "nowrap" }}>
                      <button
                        className="btn btn-sm btn-outline"
                        type="button"
                        onClick={() => setEditing(g)}
                      >
                        Edit
                      </button>{" "}
                      {g.app_enabled && <InviteButton id={g.id} />}
                    </td>
                  )}
                </tr>
              ))}
            </tbody>
          </table>
          {guardians.hasNextPage && (
            <div className="card-b">
              <button
                className="btn btn-outline"
                type="button"
                disabled={guardians.isFetchingNextPage}
                onClick={() => void guardians.fetchNextPage()}
              >
                Load more
              </button>
            </div>
          )}
        </section>
      )}
    </>
  );
}

/** Sends the app invite SMS; says when one already went today (one per guardian per day). */
function InviteButton({ id }: { id: number }) {
  const invite = useInviteGuardian();
  if (invite.isSuccess) {
    return (
      <span className="mut" role="status">
        {invite.data.queued ? "Invite queued" : "Already sent today"}
      </span>
    );
  }
  return (
    <>
      <button
        className="btn btn-sm btn-outline"
        type="button"
        disabled={invite.isPending}
        onClick={() => invite.mutate(id)}
      >
        Invite
      </button>
      {invite.isError && (
        <span role="alert" className="mut">
          {" "}
          {invite.error.message}
        </span>
      )}
    </>
  );
}

function GuardianForm({ guardian, onDone }: { guardian: GuardianListItem; onDone: () => void }) {
  const update = useUpdateGuardian(guardian.id);
  const [f, setF] = useState<GuardianUpdate>({
    version: guardian.version,
    name: guardian.name,
    mobile: guardian.mobile,
    language: guardian.language,
    app_enabled: guardian.app_enabled,
  });
  const incomplete = !f.name.trim() || !MOBILE.test(f.mobile);
  const signsOut = f.mobile !== guardian.mobile || (guardian.app_enabled && !f.app_enabled);

  return (
    <form
      className="card card-b mb12"
      style={{ display: "grid", gap: 12, maxWidth: 560 }}
      onSubmit={(e) => {
        e.preventDefault();
        update.mutate({ ...f, name: f.name.trim() }, { onSuccess: onDone });
      }}
    >
      <h2 className="fs16 b">Edit guardian</h2>
      <Field label="Name">
        <input
          className="inp"
          maxLength={120}
          value={f.name}
          onChange={(e) => setF({ ...f, name: e.target.value })}
        />
      </Field>
      <Field label="Mobile (used to sign in to the app)">
        <input
          className="inp"
          inputMode="numeric"
          maxLength={10}
          value={f.mobile}
          onChange={(e) => setF({ ...f, mobile: e.target.value.replace(/\D/g, "") })}
        />
      </Field>
      <Field label="Notification language">
        <select
          className="sel"
          value={f.language}
          onChange={(e) => setF({ ...f, language: e.target.value as GuardianUpdate["language"] })}
        >
          {LANGUAGES.map(([k, label]) => (
            <option key={k} value={k}>
              {label}
            </option>
          ))}
        </select>
      </Field>
      <label className="row" style={{ gap: 8 }}>
        <input
          type="checkbox"
          checked={f.app_enabled}
          onChange={(e) => setF({ ...f, app_enabled: e.target.checked })}
        />
        May sign in to the parent app
      </label>
      {signsOut && <p className="mut">Saving signs this guardian out of the app.</p>}
      {update.error && <p role="alert">{update.error.message}</p>}
      <div className="row" style={{ gap: 8 }}>
        <button className="btn btn-primary" type="submit" disabled={update.isPending || incomplete}>
          Save
        </button>
        <button className="btn btn-outline" type="button" onClick={onDone}>
          Cancel
        </button>
      </div>
    </form>
  );
}

type Row = StudentGuardianIn & { known: boolean };

/** A student's guardians: up to 6, one primary, who may pick the child up at the drop stop. */
export function StudentGuardiansForm({
  studentId,
  title,
  onDone,
}: {
  studentId: number;
  title: string;
  onDone: () => void;
}) {
  const current = useStudentGuardians(studentId);
  if (current.error) return <p role="alert">{current.error.message}</p>;
  if (!current.data) return <p className="mut">Loading…</p>;
  return (
    <GuardianRows
      studentId={studentId}
      title={title}
      initial={current.data.map((l) => ({
        mobile: l.guardian.mobile,
        name: l.guardian.name,
        language: l.guardian.language,
        relation: l.relation,
        is_primary: l.is_primary,
        can_pickup: l.can_pickup,
        known: true,
      }))}
      onDone={onDone}
    />
  );
}

function GuardianRows({
  studentId,
  title,
  initial,
  onDone,
}: {
  studentId: number;
  title: string;
  initial: Row[];
  onDone: () => void;
}) {
  const save = useSetStudentGuardians(studentId);
  const [rows, setRows] = useState<Row[]>(initial);
  const set = (i: number, patch: Partial<Row>) =>
    setRows(rows.map((r, j) => (j === i ? { ...r, ...patch } : r)));
  // linkExisting: the user confirmed linking the school's guardians the server named (409 guardian_exists).
  const send = (linkExisting: boolean) =>
    save.mutate(
      rows.map(({ known: _k, ...r }) => ({
        ...r,
        name: r.name.trim(),
        ...(linkExisting ? { link_existing: true } : {}),
      })),
      { onSuccess: onDone },
    );
  const mobiles = rows.map((r) => r.mobile);
  const incomplete =
    rows.some((r) => !r.name.trim() || !MOBILE.test(r.mobile)) ||
    new Set(mobiles).size !== mobiles.length;

  return (
    <form
      className="card card-b mb12"
      style={{ display: "grid", gap: 12 }}
      onSubmit={(e) => {
        e.preventDefault();
        send(false);
      }}
    >
      <h2 className="fs16 b">Guardians of {title}</h2>
      <p className="mut">
        A mobile the school already has links that guardian as they are (you are asked first if the
        name you typed differs); edit their name on the Guardians page.
      </p>
      <table className="tbl">
        <thead>
          <tr>
            <th>Mobile</th>
            <th>Name</th>
            <th>Language</th>
            <th>Relation</th>
            <th>Primary</th>
            <th>May pick up</th>
            <th />
          </tr>
        </thead>
        <tbody>
          {rows.length === 0 && (
            <tr>
              <td colSpan={7} className="mut">
                No guardians.
              </td>
            </tr>
          )}
          {rows.map((r, i) => (
            // biome-ignore lint/suspicious/noArrayIndexKey: rows have no id until saved
            <tr key={i}>
              <td>
                <input
                  className="inp"
                  inputMode="numeric"
                  maxLength={10}
                  aria-label="Mobile"
                  value={r.mobile}
                  disabled={r.known}
                  onChange={(e) => set(i, { mobile: e.target.value.replace(/\D/g, "") })}
                />
              </td>
              <td>
                <input
                  className="inp"
                  maxLength={120}
                  aria-label="Name"
                  value={r.name}
                  disabled={r.known}
                  onChange={(e) => set(i, { name: e.target.value })}
                />
              </td>
              <td>
                <select
                  className="sel"
                  aria-label="Language"
                  value={r.language}
                  disabled={r.known}
                  onChange={(e) => set(i, { language: e.target.value as Row["language"] })}
                >
                  {LANGUAGES.map(([k, label]) => (
                    <option key={k} value={k}>
                      {label}
                    </option>
                  ))}
                </select>
              </td>
              <td>
                <select
                  className="sel"
                  aria-label="Relation"
                  value={r.relation}
                  onChange={(e) => set(i, { relation: e.target.value as Row["relation"] })}
                >
                  {RELATIONS.map((k) => (
                    <option key={k} value={k}>
                      {k}
                    </option>
                  ))}
                </select>
              </td>
              <td>
                <input
                  type="radio"
                  name="primary"
                  aria-label="Primary contact"
                  checked={r.is_primary}
                  onChange={() => setRows(rows.map((x, j) => ({ ...x, is_primary: j === i })))}
                />
              </td>
              <td>
                <input
                  type="checkbox"
                  aria-label="May pick up"
                  checked={r.can_pickup}
                  onChange={(e) => set(i, { can_pickup: e.target.checked })}
                />
              </td>
              <td>
                <button
                  className="btn btn-sm btn-outline"
                  type="button"
                  onClick={() => setRows(rows.filter((_, j) => j !== i))}
                >
                  Remove
                </button>
              </td>
            </tr>
          ))}
        </tbody>
      </table>
      {save.error instanceof GuardianExists ? (
        <div
          role="alert"
          className="row"
          style={{ gap: 8, flexWrap: "wrap", alignItems: "center" }}
        >
          <span>{save.error.message}</span>
          <button
            className="btn btn-sm btn-primary"
            type="button"
            disabled={save.isPending}
            onClick={() => send(true)}
          >
            Link them as they are
          </button>
        </div>
      ) : (
        save.error && <p role="alert">{save.error.message}</p>
      )}
      <div className="row" style={{ gap: 8, flexWrap: "wrap" }}>
        <button
          className="btn btn-outline"
          type="button"
          disabled={rows.length >= 6}
          onClick={() =>
            setRows([
              ...rows,
              {
                mobile: "",
                name: "",
                language: "en",
                relation: "mother",
                is_primary: rows.length === 0,
                can_pickup: true,
                known: false,
              },
            ])
          }
        >
          Add guardian
        </button>
        <button className="btn btn-primary" type="submit" disabled={save.isPending || incomplete}>
          Save
        </button>
        <button className="btn btn-outline" type="button" onClick={onDone}>
          Cancel
        </button>
      </div>
    </form>
  );
}
