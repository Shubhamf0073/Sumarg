import { type FormEvent, useState } from "react";
import { Navigate, useNavigate } from "react-router";
import { rememberedSchoolCode, useLogin, useMe } from "../api/auth";
import { Field } from "../shell/field";
import { PortalThemeToggle } from "../shell/theme";
import { BrandMark, ErrorBanner } from "../shell/ui";

/** Portal sign-in: school code + mobile + password (docs/05 §10). The API answers every wrong combination the same way. */
export function Login() {
  const me = useMe();
  const login = useLogin();
  const navigate = useNavigate();
  const [schoolCode, setSchoolCode] = useState(rememberedSchoolCode);
  const [mobile, setMobile] = useState("");
  const [password, setPassword] = useState("");

  if (me.data) return <Navigate to="/" replace />;

  function submit(e: FormEvent) {
    e.preventDefault();
    login.mutate(
      { school_code: schoolCode.trim().toLowerCase(), mobile: mobile.trim(), password },
      { onSuccess: () => navigate("/", { replace: true }) },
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
            <div className="auth-brand-title">Sumarg</div>
            <div className="auth-brand-sub">Campus transport portal</div>
          </div>
        </div>
        <h1 className="fs20 b">Sign in</h1>
        <p className="mut fs13 mt4">
          Enter your campus / institution code, mobile number and password.
        </p>
        <form onSubmit={submit} className="auth-form">
          <Field label="Campus / institution code">
            <input
              className="inp"
              name="school_code"
              autoComplete="organization"
              autoCapitalize="none"
              placeholder="e.g. demo-school"
              required
              pattern="[A-Za-z0-9\-]{3,30}"
              value={schoolCode}
              onChange={(e) => setSchoolCode(e.target.value)}
            />
          </Field>
          <Field label="Mobile number">
            <input
              className="inp num"
              name="mobile"
              type="tel"
              inputMode="numeric"
              autoComplete="username"
              placeholder="10-digit mobile"
              required
              pattern="[6-9][0-9]{9}"
              maxLength={10}
              value={mobile}
              onChange={(e) => setMobile(e.target.value)}
            />
          </Field>
          <Field label="Password">
            <input
              className="inp"
              name="password"
              type="password"
              autoComplete="current-password"
              required
              maxLength={128}
              value={password}
              onChange={(e) => setPassword(e.target.value)}
            />
          </Field>
          {login.error && <ErrorBanner message={login.error.message} />}
          <button className="btn btn-primary btn-block" type="submit" disabled={login.isPending}>
            {login.isPending ? "Signing in…" : "Sign in"}
          </button>
        </form>
      </div>
    </div>
  );
}
