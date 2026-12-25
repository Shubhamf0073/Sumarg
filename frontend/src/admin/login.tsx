import { KeyRound } from "lucide-react";
import { Navigate, useNavigate } from "react-router";
import { useAdminLogin, useAdminMe } from "../api/admin";
import { PortalThemeToggle } from "../shell/theme";
import { BrandMark, ErrorBanner } from "../shell/ui";
import { passkeysSupported } from "./passkey";

/** Previa staff sign-in: passkey only (docs/02 A24). No e-mail is typed; the passkey names the account. */
export function AdminLogin() {
  const me = useAdminMe();
  const login = useAdminLogin();
  const navigate = useNavigate();

  if (me.data) return <Navigate to="/admin" replace />;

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
                login.mutate(undefined, { onSuccess: () => navigate("/admin", { replace: true }) })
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
      </div>
    </div>
  );
}
