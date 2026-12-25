import { Plus, Users } from "lucide-react";
import { useState } from "react";
import { useMe } from "../api/auth";
import { useCampuses } from "../api/campuses";
import {
  type User,
  type UserFields,
  useCreateUser,
  useNewPasswordLink,
  useResetPIN,
  useUpdateUser,
  useUsers,
} from "../api/users";
import { can } from "../lib/perms";
import { Field } from "../shell/field";
import { EmptyState, ErrorBanner, LoadingTable, PageHeader, TableWrap } from "../shell/ui";

type Role = UserFields["role"];

const ROLES: Record<Role, string> = {
  owner: "Owner",
  admin: "Admin",
  transport_manager: "Transport manager",
  driver: "Driver",
  attendant: "Attendant",
};

/** docs/05 §2: nobody makes or edits a user above their own role (the API enforces; this hides what it'd refuse). */
const RANK: Record<string, number> = {
  owner: 3,
  admin: 2,
  transport_manager: 1,
  driver: 0,
  attendant: 0,
};
const rank = (r: string) => RANK[r] ?? -1;
const isCrew = (r: string) => r === "driver" || r === "attendant";

/** A secret just issued: shown once, never stored by the portal. */
type Shown = { name: string; url?: string; pin?: string };

/** `/settings/users`: staff and crew logins. `settings` (owner, admin) manages them (docs/05 §2). */
export function UsersPage() {
  const me = useMe();
  const users = useUsers();
  const campuses = useCampuses();
  const link = useNewPasswordLink();
  const pin = useResetPIN();
  const [editing, setEditing] = useState<User | "new" | null>(null);
  const [shown, setShown] = useState<Shown | null>(null);
  const perms = new Set(me.data?.permissions ?? []);
  const canEdit = can(perms, "settings") && !me.data?.read_only;
  const myRole = me.data?.user?.role ?? "";
  const myId = me.data?.user?.id;
  const campusName = new Map((campuses.data ?? []).map((c) => [c.id, c.code]));
  const reaches = (u: User) => rank(u.role) <= rank(myRole);

  return (
    <>
      <PageHeader
        title="Users"
        subtitle="Manage portal staff and crew app accounts."
        actions={
          canEdit &&
          editing === null && (
            <button className="btn btn-primary" type="button" onClick={() => setEditing("new")}>
              <Plus size={16} aria-hidden="true" />
              Add user
            </button>
          )
        }
      />
      {shown && <SecretCard shown={shown} onClose={() => setShown(null)} />}
      {editing !== null && (
        <UserForm
          key={editing === "new" ? "new" : `${editing.id}.${editing.version}`}
          user={editing === "new" ? null : editing}
          onDone={(issued) => {
            setEditing(null);
            if (issued) setShown(issued);
          }}
        />
      )}
      {users.error && <ErrorBanner message={users.error.message} />}
      {(link.error || pin.error) && <ErrorBanner message={(link.error ?? pin.error)?.message} />}
      <section className="card">
        {users.isPending && !users.data ? (
          <LoadingTable rows={5} cols={6} />
        ) : users.data && users.data.length === 0 ? (
          <EmptyState icon={<Users size={22} />} title="No users yet" />
        ) : (
          <TableWrap>
            <table className="tbl">
              <thead>
                <tr>
                  <th>Name</th>
                  <th>Mobile</th>
                  <th>Role</th>
                  <th>Campus</th>
                  <th>Sign-in</th>
                  {canEdit && <th />}
                </tr>
              </thead>
              <tbody>
                {users.data?.map((u) => (
                  <tr key={u.id}>
                    <td className="sb6">
                      {u.name}
                      {u.id === myId && (
                        <span className="mut fs12" style={{ fontWeight: 400 }}>
                          {" "}
                          (you)
                        </span>
                      )}
                    </td>
                    <td className="num nowrap">{u.mobile}</td>
                    <td className="nowrap">{ROLES[u.role]}</td>
                    <td className="nowrap">
                      {u.campus_id ? (campusName.get(u.campus_id) ?? "—") : "All campuses"}
                    </td>
                    <td>
                      {!u.is_active ? (
                        <span className="bd bd-gray">deactivated</span>
                      ) : u.secret_set ? (
                        <span className="bd bd-green">active</span>
                      ) : (
                        <span className="bd bd-yellow">
                          {isCrew(u.role) ? "PIN not changed yet" : "password not set"}
                        </span>
                      )}
                    </td>
                    {canEdit && (
                      <td>
                        <div className="row nowrap" style={{ gap: 6, justifyContent: "flex-end" }}>
                          {reaches(u) && (
                            <button
                              className="btn btn-sm btn-outline"
                              type="button"
                              onClick={() => setEditing(u)}
                            >
                              Edit
                            </button>
                          )}
                          {reaches(u) && u.is_active && !isCrew(u.role) && (
                            <button
                              className="btn btn-sm btn-outline"
                              type="button"
                              disabled={link.isPending}
                              onClick={() =>
                                link.mutate(u.id, {
                                  onSuccess: (l) => setShown({ name: u.name, url: l.url }),
                                })
                              }
                            >
                              New password link
                            </button>
                          )}
                          {u.is_active && isCrew(u.role) && (
                            <button
                              className="btn btn-sm btn-outline"
                              type="button"
                              disabled={pin.isPending}
                              onClick={() =>
                                pin.mutate(u.id, {
                                  onSuccess: (p) => setShown({ name: u.name, pin: p.pin }),
                                })
                              }
                            >
                              Reset PIN
                            </button>
                          )}
                        </div>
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

/** The one-time link or PIN, shown once. Hand it to the person directly (their own WhatsApp/SMS), never a group. */
function SecretCard({ shown, onClose }: { shown: Shown; onClose: () => void }) {
  return (
    <section
      className="card mb16"
      role="status"
      style={{ borderColor: "var(--brand-border)", background: "var(--brand-soft)" }}
    >
      <div className="card-h" style={{ borderBottomColor: "var(--brand-border)" }}>
        <span className="card-t">
          {shown.url ? `Set-password link for ${shown.name}` : `New PIN for ${shown.name}`}
        </span>
      </div>
      <div className="card-b" style={{ display: "grid", gap: 10 }}>
        {shown.url ? (
          <input className="inp m5" readOnly value={shown.url} onFocus={(e) => e.target.select()} />
        ) : (
          <p className="fs22 b m5 num">{shown.pin}</p>
        )}
        <p className="mut fs12">
          Shown only now. {shown.url ? "Works once, for 72 hours. " : ""}
          {shown.pin ? "The app asks them to change it when they sign in. " : ""}
          Send it to the person directly, never to a group.
        </p>
        <div>
          <button className="btn btn-outline" type="button" onClick={onClose}>
            Done
          </button>
        </div>
      </div>
    </section>
  );
}

function fieldsOf(u: User): UserFields {
  return {
    name: u.name,
    mobile: u.mobile,
    role: u.role,
    ...(u.campus_id ? { campus_id: u.campus_id } : {}),
    ...(u.email ? { email: u.email } : {}),
  };
}

/** Optional values: blank → left out; an owner covers every campus. */
function clean(f: UserFields): UserFields {
  const out: UserFields = { ...f, name: f.name.trim(), mobile: f.mobile.replace(/\D/g, "") };
  if (!out.email?.trim()) delete out.email;
  if (!out.campus_id || out.role === "owner") delete out.campus_id;
  return out;
}

function UserForm({ user, onDone }: { user: User | null; onDone: (issued?: Shown) => void }) {
  const me = useMe();
  const campuses = useCampuses();
  const create = useCreateUser();
  const update = useUpdateUser(user?.id ?? 0);
  const myRole = me.data?.user?.role ?? "";
  const ownCampus = me.data?.user?.campus_id ?? null;
  const self = user?.id === me.data?.user?.id;
  const [f, setF] = useState<UserFields>(
    user
      ? fieldsOf(user)
      : {
          name: "",
          mobile: "",
          role: "transport_manager",
          ...(ownCampus ? { campus_id: ownCampus } : {}),
        },
  );
  const [active, setActive] = useState(user?.is_active ?? true);
  const save = user ? update : create;
  const set = <K extends keyof UserFields>(k: K, v: UserFields[K]) => setF({ ...f, [k]: v });
  // Same family only once created (a portal user can't become crew); never above the caller's rank.
  const roles = (Object.keys(ROLES) as Role[]).filter(
    (r) => rank(r) <= rank(myRole) && (!user || isCrew(r) === isCrew(user.role)),
  );
  const choices = (campuses.data ?? []).filter(
    (c) => (c.is_active || c.id === user?.campus_id) && (ownCampus == null || c.id === ownCampus),
  );
  const done = (r: { user: User; link?: { url: string }; pin?: string }) =>
    onDone(r.link || r.pin ? { name: r.user.name, url: r.link?.url, pin: r.pin } : undefined);

  return (
    <form
      className="card mb16"
      onSubmit={(e) => {
        e.preventDefault();
        const body = clean(f);
        if (user)
          update.mutate({ ...body, version: user.version, is_active: active }, { onSuccess: done });
        else create.mutate(body, { onSuccess: done });
      }}
    >
      <div className="card-h">
        <span className="card-t">{user ? `Edit ${user.name}` : "Add user"}</span>
      </div>
      <div className="card-b" style={{ display: "grid", gap: 14 }}>
        <div className="form-grid">
          <Field label="Name">
            <input
              className="inp"
              required
              maxLength={120}
              value={f.name}
              onChange={(e) => set("name", e.target.value)}
            />
          </Field>
          <Field label="Mobile">
            <input
              className="inp num"
              required
              inputMode="numeric"
              placeholder="98XXXXXXXX"
              pattern="[6-9][0-9]{9}"
              maxLength={10}
              value={f.mobile}
              onChange={(e) => set("mobile", e.target.value.replace(/\D/g, ""))}
            />
          </Field>
          <Field label="Email (optional)">
            <input
              className="inp"
              type="email"
              maxLength={254}
              value={f.email ?? ""}
              onChange={(e) => set("email", e.target.value)}
            />
          </Field>
        </div>
        <div className="form-grid">
          <Field label="Role">
            <select
              className="sel"
              value={f.role}
              disabled={self}
              onChange={(e) => set("role", e.target.value as Role)}
            >
              {roles.map((r) => (
                <option key={r} value={r}>
                  {ROLES[r]}
                </option>
              ))}
            </select>
          </Field>
          {f.role !== "owner" && (
            <Field label="Campus">
              <select
                className="sel"
                value={f.campus_id ?? ""}
                disabled={self}
                onChange={(e) =>
                  set("campus_id", e.target.value ? Number(e.target.value) : undefined)
                }
              >
                {ownCampus == null && <option value="">All campuses</option>}
                {choices.map((c) => (
                  <option key={c.id} value={c.id}>
                    {c.code} · {c.name}
                    {c.is_active ? "" : " (inactive)"}
                  </option>
                ))}
              </select>
            </Field>
          )}
          {user && !self && (
            <Field label="Status">
              <select
                className="sel"
                value={active ? "active" : "inactive"}
                onChange={(e) => setActive(e.target.value === "active")}
              >
                <option value="active">Active</option>
                <option value="inactive">Deactivated (signs them out)</option>
              </select>
            </Field>
          )}
        </div>
        {!user && (
          <p className="mut fs12">
            {isCrew(f.role)
              ? "A 6-digit PIN for the driver app is shown once after saving."
              : "A one-time set-password link is shown once after saving."}
          </p>
        )}
        {save.error && <ErrorBanner message={save.error.message} />}
        <div className="row" style={{ gap: 8 }}>
          <button className="btn btn-primary" type="submit" disabled={save.isPending}>
            {user ? "Save" : "Add user"}
          </button>
          <button className="btn btn-outline" type="button" onClick={() => onDone()}>
            Cancel
          </button>
        </div>
      </div>
    </form>
  );
}
