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
      <div className="row" style={{ alignItems: "center", marginBottom: 16 }}>
        <h1 className="fs20 b">Users</h1>
        <span className="sp" style={{ flex: 1 }} />
        {canEdit && editing === null && (
          <button className="btn btn-primary" type="button" onClick={() => setEditing("new")}>
            Add user
          </button>
        )}
      </div>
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
      {users.error && <p role="alert">{users.error.message}</p>}
      {(link.error || pin.error) && <p role="alert">{(link.error ?? pin.error)?.message}</p>}
      {users.data && (
        <section className="card">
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
              {users.data.map((u) => (
                <tr key={u.id}>
                  <td className="b">
                    {u.name}
                    {u.id === myId && <span className="mut fs12"> (you)</span>}
                  </td>
                  <td>{u.mobile}</td>
                  <td>{ROLES[u.role]}</td>
                  <td>{u.campus_id ? (campusName.get(u.campus_id) ?? "—") : "All campuses"}</td>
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
                    <td className="row" style={{ gap: 6 }}>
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
                    </td>
                  )}
                </tr>
              ))}
            </tbody>
          </table>
        </section>
      )}
    </>
  );
}

/** The one-time link or PIN, shown once. Hand it to the person directly (their own WhatsApp/SMS), never a group. */
function SecretCard({ shown, onClose }: { shown: Shown; onClose: () => void }) {
  return (
    <section className="card mb12" role="status">
      <div className="card-h">
        <span className="card-t">
          {shown.url ? `Set-password link for ${shown.name}` : `New PIN for ${shown.name}`}
        </span>
      </div>
      <div className="card-b">
        {shown.url ? (
          <input className="inp" readOnly value={shown.url} onFocus={(e) => e.target.select()} />
        ) : (
          <p className="fs20 b">{shown.pin}</p>
        )}
        <p className="mut fs12 mt8">
          Shown only now.{" "}
          {shown.url
            ? "Works once, for 72 hours."
            : "They must change it after signing in to the driver app."}{" "}
          Send it to the person directly, never to a group.
        </p>
        <button className="btn btn-outline mt8" type="button" onClick={onClose}>
          Done
        </button>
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
      className="card mb12"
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
      <div className="card-b">
        <div className="row" style={{ gap: 12, flexWrap: "wrap" }}>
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
              className="inp"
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
        <div className="row mt8" style={{ gap: 12, flexWrap: "wrap" }}>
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
          <p className="mut fs12 mt8">
            {isCrew(f.role)
              ? "A 6-digit PIN for the driver app is shown once after saving."
              : "A one-time set-password link is shown once after saving."}
          </p>
        )}
        {save.error && (
          <p role="alert" className="mt8">
            {save.error.message}
          </p>
        )}
        <div className="row mt12" style={{ gap: 8 }}>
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
