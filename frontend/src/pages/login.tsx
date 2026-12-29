import { type FormEvent, useState } from "react";
import { Navigate, useNavigate } from "react-router";
import { rememberedSchoolCode, useLogin, useMe } from "../api/auth";
import { Field } from "../shell/field";
import { PortalThemeToggle } from "../shell/theme";
import { ErrorBanner, SumargMark } from "../shell/ui";

/**
 * Minimal route-with-yellow-bus illustration heading toward a crisp white campus silhouette.
 * Uses only Bus Yellow (#F5B800) and navy-surface whites — zero dependencies.
 */
function RouteHeroIllustration() {
  return (
    <svg viewBox="0 0 460 150" fill="none" aria-hidden="true">
      {/* Subtle horizon & dashed route line */}
      <line x1="16" y1="126" x2="444" y2="126" stroke="rgba(255,255,255,0.18)" strokeWidth="1.5" />
      <path
        d="M28 112 C 110 112, 130 88, 220 88 C 288 88, 310 108, 368 108"
        stroke="rgba(180,192,232,0.55)"
        strokeWidth="2.5"
        strokeDasharray="6 6"
        strokeLinecap="round"
      />
      {/* Stop dots */}
      <circle cx="28" cy="112" r="5" fill="#B4C0E8" />
      <circle cx="116" cy="96" r="5" fill="#B4C0E8" />
      <circle cx="284" cy="94" r="5" fill="rgba(255,255,255,0.35)" />

      {/* School-bus yellow (#F5B800) minimal bus */}
      <g transform="translate(174 62)">
        <rect x="0" y="4" width="66" height="30" rx="7" fill="#F5B800" />
        <rect x="6" y="10" width="14" height="10" rx="2.5" fill="#19235B" />
        <rect x="24" y="10" width="14" height="10" rx="2.5" fill="#19235B" />
        <rect x="42" y="10" width="18" height="10" rx="2.5" fill="#19235B" />
        <circle cx="16" cy="34" r="6" fill="#0D111E" stroke="#FFFFFF" strokeWidth="2" />
        <circle cx="50" cy="34" r="6" fill="#0D111E" stroke="#FFFFFF" strokeWidth="2" />
        <rect x="60" y="25" width="6" height="4" rx="1.5" fill="#FFFFFF" />
      </g>

      {/* Crisp white campus silhouette */}
      <g transform="translate(352 46)">
        <rect x="24" y="12" width="44" height="68" rx="3" fill="#FFFFFF" opacity="0.96" />
        <path d="M18 14 L46 0 L74 14 Z" fill="#FFFFFF" />
        <rect x="0" y="34" width="26" height="46" rx="2" fill="#FFFFFF" opacity="0.88" />
        <rect x="66" y="34" width="26" height="46" rx="2" fill="#FFFFFF" opacity="0.88" />
        {/* Windows */}
        <rect x="33" y="24" width="9" height="11" rx="1.5" fill="#19235B" />
        <rect x="50" y="24" width="9" height="11" rx="1.5" fill="#19235B" />
        <rect x="33" y="42" width="9" height="11" rx="1.5" fill="#19235B" />
        <rect x="50" y="42" width="9" height="11" rx="1.5" fill="#19235B" />
        <rect x="8" y="44" width="10" height="9" rx="1.5" fill="#19235B" />
        <rect x="74" y="44" width="10" height="9" rx="1.5" fill="#19235B" />
        {/* Main door */}
        <rect x="40" y="60" width="12" height="20" rx="2" fill="#2446C8" />
      </g>
    </svg>
  );
}

/**
 * Portal sign-in (ADR A44 v2.1): 50/50 split screen on desktop, stacked on mobile.
 * Institution-inclusive A40 copy; the API answers every wrong combination the same way.
 */
export function Login() {
  const me = useMe();
  const login = useLogin();
  const navigate = useNavigate();
  const remembered = rememberedSchoolCode();
  const [schoolCode, setSchoolCode] = useState(remembered);
  const [mobile, setMobile] = useState("");
  const [password, setPassword] = useState("");
  const [showPassword, setShowPassword] = useState(false);

  if (me.data) return <Navigate to="/" replace />;

  function submit(e: FormEvent) {
    e.preventDefault();
    login.mutate(
      { school_code: schoolCode.trim().toLowerCase(), mobile: mobile.trim(), password },
      { onSuccess: () => navigate("/", { replace: true }) },
    );
  }

  return (
    <div className="auth-split">
      <section className="auth-hero" aria-label="Sumarg">
        <div className="auth-hero-brand">
          <SumargMark size={36} />
          <span className="auth-hero-wordmark">Sumarg</span>
        </div>

        <div className="auth-hero-copy">
          <h2 className="auth-hero-title">Every student accounted for, on every trip.</h2>
        </div>

        <div className="auth-hero-art">
          <RouteHeroIllustration />
        </div>
      </section>

      <main className="auth-panel">
        <div className="auth-theme-slot">
          <PortalThemeToggle />
        </div>

        <div className="auth-panel-inner">
          <h1 className="auth-panel-title">Sign in</h1>
          <p className="auth-panel-sub">For campus admins, owners and transport managers.</p>

          <form onSubmit={submit} className="auth-form">
            <div>
              <Field label="Campus / Institution code">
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
              {remembered && (
                <div className="auth-remember-note">Remembered on this browser.</div>
              )}
            </div>

            <Field label="Mobile number">
              <div className="auth-phone-group">
                <span className="auth-phone-prefix" aria-hidden="true">
                  +91
                </span>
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
              </div>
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

            {login.error && <ErrorBanner message={login.error.message} />}

            <button
              className="btn btn-primary btn-block auth-submit"
              type="submit"
              disabled={login.isPending}
            >
              {login.isPending ? "Signing in…" : "Sign in"}
            </button>
          </form>

          <p className="auth-footer">
            Students, parents, drivers and attendants sign in from the Sumarg app on their phone.
          </p>
        </div>
      </main>
    </div>
  );
}
