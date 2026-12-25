import { type FormEvent, useState } from "react";
import { useChangePassword, useMe } from "../api/auth";
import { Field } from "../shell/field";
import { ErrorBanner, PageHeader } from "../shell/ui";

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
    <>
      <PageHeader title="Account" subtitle="Manage your portal password." />
      <section className="card" style={{ maxWidth: 440 }}>
        <div className="card-h">
          <span className="card-t">Change password</span>
        </div>
        <div className="card-b">
          <p className="mut fs12 mb12">
            At least {MIN} characters. Other browsers signed in as you will be signed out.
          </p>
          {change.isSuccess && <ErrorBanner tone="ok" message="Password changed." />}
          <form onSubmit={submit} style={{ display: "grid", gap: 14 }}>
            <Field label="Current password">
              <input
                className="inp"
                type="password"
                autoComplete="current-password"
                required
                maxLength={128}
                value={current}
                onChange={(e) => setCurrent(e.target.value)}
              />
            </Field>
            <Field label="New password">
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
            </Field>
            <Field label="Type it again">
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
            </Field>
            {mismatch && <ErrorBanner message="The two new passwords are different." />}
            {change.error && <ErrorBanner message={change.error.message} />}
            <div>
              <button
                className="btn btn-primary"
                type="submit"
                disabled={change.isPending || mismatch || readOnly}
              >
                {change.isPending ? "Saving…" : "Change password"}
              </button>
            </div>
          </form>
        </div>
      </section>
    </>
  );
}
