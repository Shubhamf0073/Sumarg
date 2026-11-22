import { type FormEvent, useState } from "react";
import { useChangePassword, useMe } from "../api/auth";

const MIN = 10;

/** `/account`: any signed-in staff user changes their own password. Other browsers signed in as them are signed out. */
export function AccountPage() {
  const me = useMe();
  const change = useChangePassword();
  const [current, setCurrent] = useState("");
  const [next, setNext] = useState("");
  const [confirm, setConfirm] = useState("");
  const mismatch = confirm !== "" && confirm !== next;
  const readOnly = me.data?.read_only ?? false;

  function submit(e: FormEvent) {
    e.preventDefault();
    if (mismatch) return;
    change.mutate(
      { current_password: current, new_password: next },
      {
        onSuccess: () => {
          setCurrent("");
          setNext("");
          setConfirm("");
        },
      },
    );
  }

  return (
    <section className="card" style={{ maxWidth: 420 }}>
      <div className="card-h">
        <span className="card-t">Change password</span>
      </div>
      <div className="card-b">
        <p className="mut fs12">
          At least {MIN} characters. Other browsers signed in as you will be signed out.
        </p>
        {change.isSuccess && (
          <p role="status" className="mt8">
            Password changed.
          </p>
        )}
        <form onSubmit={submit} className="mt16" style={{ display: "grid", gap: 12 }}>
          <label>
            <span className="mut">Current password</span>
            <input
              className="inp"
              type="password"
              autoComplete="current-password"
              required
              maxLength={128}
              value={current}
              onChange={(e) => setCurrent(e.target.value)}
            />
          </label>
          <label>
            <span className="mut">New password</span>
            <input
              className="inp"
              type="password"
              autoComplete="new-password"
              required
              minLength={MIN}
              maxLength={128}
              value={next}
              onChange={(e) => setNext(e.target.value)}
            />
          </label>
          <label>
            <span className="mut">Type it again</span>
            <input
              className="inp"
              type="password"
              autoComplete="new-password"
              required
              minLength={MIN}
              maxLength={128}
              value={confirm}
              onChange={(e) => setConfirm(e.target.value)}
            />
          </label>
          {mismatch && <p role="alert">The two new passwords are different.</p>}
          {change.error && (
            <p role="alert" style={{ color: "var(--red, #c62828)" }}>
              {change.error.message}
            </p>
          )}
          <button
            className="btn btn-primary"
            type="submit"
            disabled={change.isPending || mismatch || readOnly}
          >
            {change.isPending ? "Saving…" : "Change password"}
          </button>
        </form>
      </div>
    </section>
  );
}
