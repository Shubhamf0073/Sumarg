import { type FormEvent, useState } from "react";
import { Link } from "react-router";
import { useSetPassword } from "../api/auth";
import { Field } from "../shell/field";
import { BrandMark, ErrorBanner } from "../shell/ui";

const MIN = 10;

/** `/set-password#<tenant_id>.<token>`: a one-time link from Previa or the school (72 h). The token stays in the
 * fragment, so it is never sent in a URL or logged; the page posts it. */
export function SetPassword() {
  const [token] = useState(() => window.location.hash.slice(1));
  const set = useSetPassword();
  const [password, setPassword] = useState("");
  const [confirm, setConfirm] = useState("");
  const mismatch = confirm !== "" && confirm !== password;

  function submit(e: FormEvent) {
    e.preventDefault();
    if (mismatch) return;
    set.mutate(
      { token, password },
      {
        onSuccess: () => {
          setPassword("");
          setConfirm("");
          window.history.replaceState(null, "", window.location.pathname);
        },
      },
    );
  }

  return (
    <div className="auth-shell">
      <div className="auth-card">
        <div className="auth-brand">
          <BrandMark size="lg" />
          <div>
            <div className="auth-brand-title">Sumarg</div>
            <div className="auth-brand-sub">Campus transport portal</div>
          </div>
        </div>
        {set.isSuccess ? (
          <>
            <h1 className="fs20 b">Password set</h1>
            <p className="mut fs13 mt8">
              Sign in with your campus / institution code, mobile number and the new password.
            </p>
            <div className="mt16">
              <ErrorBanner tone="ok" message="Your account is ready to use." />
            </div>
            <Link className="btn btn-primary btn-block mt16" to="/login">
              Go to sign in
            </Link>
          </>
        ) : (
          <>
            <h1 className="fs20 b">Set your password</h1>
            <p className="mut fs13 mt4">At least {MIN} characters. This link works once.</p>
            {!token ? (
              <div className="mt16">
                <ErrorBanner message="This link is incomplete. Open it again from the message you received." />
              </div>
            ) : (
              <form onSubmit={submit} className="auth-form">
                <Field label="New password">
                  <input
                    className="inp"
                    type="password"
                    autoComplete="new-password"
                    required
                    minLength={MIN}
                    maxLength={128}
                    value={password}
                    onChange={(e) => setPassword(e.target.value)}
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
                {mismatch && <ErrorBanner message="The two passwords are different." />}
                {set.error && <ErrorBanner message={set.error.message} />}
                <button
                  className="btn btn-primary btn-block"
                  type="submit"
                  disabled={set.isPending || mismatch}
                >
                  {set.isPending ? "Saving…" : "Set password"}
                </button>
              </form>
            )}
          </>
        )}
      </div>
    </div>
  );
}
