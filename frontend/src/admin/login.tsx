import { KeyRound } from "lucide-react";
import { type FormEvent, useState } from "react";
import { Navigate, useNavigate } from "react-router";
import {
  useAdminLogin,
  useAdminMe,
  useAdminStagingLogin,
  useAuthConfig,
} from "../api/admin";
import { Field } from "../shell/field";
import { PortalThemeToggle } from "../shell/theme";
import { BrandMark, ErrorBanner } from "../shell/ui";
import { passkeysSupported } from "./passkey";

/** Previa staff sign-in: passkey only in prod (docs/02 A24); email+password on staging zero-2FA (A46). */
export function AdminLogin() {
  const me = useAdminMe();
  const authConfig = useAuthConfig();
  const login = useAdminLogin();
  const stagingLogin = useAdminStagingLogin();
  const navigate = useNavigate();
  const [email, setEmail] = useState("");
  const [password, setPassword] = useState("");
  const [showPassword, setShowPassword] = useState(false);

  if (me.data) return <Navigate to="/admin" replace />;

  const isStagingDirect = authConfig.data?.staging_disable_2fa === true;

  function submitStaging(e: FormEvent) {
    e.preventDefault();
    stagingLogin.mutate(
      { email: email.trim(), password },
      { onSuccess: () => navigate("/admin", { replace: true }) },
    );
  }

  return (
    <div className="auth-shell">
      <div className="auth-theme-slot">
        <PortalThemeToggle />
      </div>
      <div className="auth-card">
        <div className="auth-brand">
          <BrandMark size="lg" />
          <div>
            <div className="auth-brand-title">Previa Admin</div>
            <div className="auth-brand-sub">Sumarg platform console</div>
          </div>
        </div>
        {isStagingDirect ? (
          <>
            <div
              style={{
                display: "inline-flex",
                alignItems: "center",
                gap: 6,
                padding: "4px 10px",
                borderRadius: 999,
                border: "1px solid var(--line)",
                background: "var(--brand-soft)",
                color: "var(--accent)",
                fontSize: 12,
                fontWeight: 600,
                marginBottom: 12,
              }}
            >
              Staging · Direct sign-in (2FA off)
            </div>
            <h1 className="fs20 b">Sign in</h1>
            <p className="mut fs13 mt4">Sign in with your staging admin email and password.</p>
            <form onSubmit={submitStaging} className="auth-form">
              <Field label="Email">
                <input
                  className="inp"
                  name="email"
                  type="email"
                  autoComplete="username"
                  autoCapitalize="none"
                  placeholder="admin@staging.sumarg.previasoftwares.com"
                  required
                  maxLength={254}
                  value={email}
                  onChange={(e) => setEmail(e.target.value)}
                />
              </Field>
              <Field label="Password">
                <div className="auth-pw-wrap">
                  <input
                    className="inp"
                    name="password"
                    type={showPassword ? "text" : "password"}
                    autoComplete="current-password"
                    required
                    maxLength={128}
                    value={password}
                    onChange={(e) => setPassword(e.target.value)}
                  />
                  <button
                    type="button"
                    className="auth-pw-toggle"
                    onClick={() => setShowPassword((v) => !v)}
                    aria-label={showPassword ? "Hide password" : "Show password"}
                    aria-pressed={showPassword}
                  >
                    {showPassword ? "Hide" : "Show"}
                  </button>
                </div>
              </Field>
              {stagingLogin.error && <ErrorBanner message={stagingLogin.error.message} />}
              <button
                className="btn btn-primary btn-block auth-submit"
                type="submit"
                disabled={stagingLogin.isPending}
              >
                {stagingLogin.isPending ? "Signing in…" : "Sign in"}
              </button>
            </form>
          </>
        ) : (
          <>
            <h1 className="fs20 b">Sign in</h1>
            <p className="mut fs13 mt4">Authenticate using your registered passkey.</p>
            {!passkeysSupported() ? (
              <div className="mt16">
                <ErrorBanner message="This browser can't use passkeys. Use a current Chrome, Safari, Edge or Firefox." />
              </div>
            ) : (
              <div className="auth-form">
                {login.error && <ErrorBanner message={login.error.message} />}
                <button
                  className="btn btn-primary btn-block"
                  type="button"
                  disabled={login.isPending}
                  onClick={() =>
                    login.mutate(undefined, {
                      onSuccess: () => navigate("/admin", { replace: true }),
                    })
                  }
                >
                  <KeyRound size={16} aria-hidden="true" />
                  {login.isPending ? "Waiting for your passkey…" : "Sign in with passkey"}
                </button>
                <p className="mut fs12">
                  New to Previa Admin, or lost your passkey? Ask a superadmin for an enrolment link.
                </p>
              </div>
            )}
          </>
        )}
      </div>
    </div>
  );
}
