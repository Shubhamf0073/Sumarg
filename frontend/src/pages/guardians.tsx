import { QrCode, ShieldCheck } from "lucide-react";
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
import { useVocab } from "../lib/vocab";
import { Field } from "../shell/field";
import { EmptyState, ErrorBanner, LoadingTable, PageHeader, TableWrap } from "../shell/ui";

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
  const v = useVocab();
  const [q, setQ] = useState("");
  const guardians = useGuardians(q);
  const [editing, setEditing] = useState<GuardianListItem | null>(null);
  const perms = new Set(me.data?.permissions ?? []);
  const canEdit = can(perms, "transport") && !me.data?.read_only;
  const rows = guardians.data?.pages.flatMap((p) => p.items) ?? [];

  return (
    <>
      <PageHeader
        title="Guardians"
        subtitle="Added from a student (Students → Guardians). Edit details or manage app access here."
        actions={
          <Link className="btn btn-outline" to="/guardians/qr">
            <QrCode size={16} aria-hidden="true" />
            {v.dest} QR code
          </Link>
        }
      />
      {editing && (
        <GuardianForm
          key={`${editing.id}.${editing.version}`}
          guardian={editing}
          onDone={() => setEditing(null)}
        />
      )}
      <div className="filter-bar">
        <div className="filter-bar-search">
          <input
            className="inp"
            type="search"
            placeholder="Search name or mobile"
            aria-label="Search name or mobile"
            maxLength={60}
            value={q}
            onChange={(e) => setQ(e.target.value)}
          />
        </div>
      </div>
      {guardians.error && <ErrorBanner message={guardians.error.message} />}
      <section className="card">
        {guardians.isPending && !guardians.data ? (
          <LoadingTable rows={5} cols={6} />
        ) : guardians.data && rows.length === 0 ? (
          <EmptyState
            icon={<ShieldCheck size={22} />}
            title={q.trim() ? "No matching guardians" : "No guardians yet"}
            description="Link parents and pickup persons from each student's Guardians panel."
          />
        ) : (
          <TableWrap>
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
                {rows.map((g) => (
                  <tr key={g.id}>
                    <td className="sb6">{g.name}</td>
                    <td className="num nowrap">{g.mobile}</td>
                    <td>{LANGUAGES.find(([k]) => k === g.language)?.[1] ?? g.language}</td>
                    <td className="num">{g.children}</td>
                    <td>
                      {g.app_enabled ? (
                        <span className="bd bd-green">on</span>
                      ) : (
                        <span className="bd bd-gray">off</span>
                      )}
                    </td>
                    {canEdit && (
                      <td>
                        <div className="row nowrap" style={{ gap: 6, justifyContent: "flex-end" }}>
                          <button
                            className="btn btn-sm btn-outline"
                            type="button"
                            onClick={() => setEditing(g)}
                          >
                            Edit
                          </button>
                          {g.app_enabled && <InviteButton id={g.id} />}
                        </div>
                      </td>
                    )}
                  </tr>
                ))}
              </tbody>
            </table>
          </TableWrap>
        )}
        {guardians.hasNextPage && (
          <div className="card-b" style={{ borderTop: "1px solid var(--line)" }}>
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
    </>
  );
}

/** Sends the app invite SMS; says when one already went today (one per guardian per day). */
function InviteButton({ id }: { id: number }) {
  const invite = useInviteGuardian();
  if (invite.isSuccess) {
    return (
      <span className="mut fs12" role="status">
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
        <span role="alert" className="c-red fs12">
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
      className="card mb16"
      style={{ maxWidth: 560 }}
      onSubmit={(e) => {
        e.preventDefault();
        update.mutate({ ...f, name: f.name.trim() }, { onSuccess: onDone });
      }}
    >
      <div className="card-h">
        <span className="card-t">Edit guardian</span>
      </div>
      <div className="card-b" style={{ display: "grid", gap: 12 }}>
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
            className="inp num"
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
        <label className="chkrow">
          <input
            type="checkbox"
            checked={f.app_enabled}
            onChange={(e) => setF({ ...f, app_enabled: e.target.checked })}
          />
          <span>May sign in to the parent app</span>
        </label>
        {signsOut && (
          <ErrorBanner tone="warn" message="Saving signs this guardian out of the app." />
        )}
        {update.error && <ErrorBanner message={update.error.message} />}
        <div className="row" style={{ gap: 8 }}>
          <button
            className="btn btn-primary"
            type="submit"
            disabled={update.isPending || incomplete}
          >
            Save
          </button>
          <button className="btn btn-outline" type="button" onClick={onDone}>
            Cancel
          </button>
        </div>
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
  if (current.error) return <ErrorBanner message={current.error.message} />;
  if (!current.data) {
    return (
      <section className="card mb16">
        <LoadingTable rows={2} cols={5} />
      </section>
    );
  }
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
      className="card mb16"
      onSubmit={(e) => {
        e.preventDefault();
        send(false);
      }}
    >
      <div className="card-h">
        <span className="card-t">Guardians of {title}</span>
      </div>
      <div className="card-b" style={{ display: "grid", gap: 12 }}>
        <p className="mut fs13">
          A mobile the school already has links that guardian as they are (you are asked first if
          the name you typed differs); edit their name on the Guardians page.
        </p>
        <TableWrap>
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
                      className="inp num"
                      inputMode="numeric"
                      maxLength={10}
                      style={{ minWidth: 120 }}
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
                      style={{ minWidth: 150 }}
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
                      style={{ minWidth: 110 }}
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
                      style={{ minWidth: 120 }}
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
                  <td style={{ textAlign: "center" }}>
                    <input
                      type="radio"
                      name="primary"
                      aria-label="Primary contact"
                      checked={r.is_primary}
                      onChange={() => setRows(rows.map((x, j) => ({ ...x, is_primary: j === i })))}
                    />
                  </td>
                  <td style={{ textAlign: "center" }}>
                    <input
                      type="checkbox"
                      aria-label="May pick up"
                      checked={r.can_pickup}
                      onChange={(e) => set(i, { can_pickup: e.target.checked })}
                    />
                  </td>
                  <td style={{ textAlign: "right" }}>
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
        </TableWrap>
        {save.error instanceof GuardianExists ? (
          <div className="alert-box alert-warn" style={{ alignItems: "center", flexWrap: "wrap" }}>
            <span style={{ flex: "1 1 220px" }}>{save.error.message}</span>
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
          save.error && <ErrorBanner message={save.error.message} />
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
      </div>
    </form>
  );
}
