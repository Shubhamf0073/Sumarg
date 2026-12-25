import { Fingerprint } from "lucide-react";
import { useEffect, useState } from "react";
import { useNavigate } from "react-router";
import { useAdminEnrol } from "../api/admin";
import { BrandMark, ErrorBanner } from "../shell/ui";
import { passkeysSupported } from "./passkey";

const TOKEN_RE = /^[A-Za-z0-9_-]{43}$/;

/**
 * One-time enrolment link: `/admin/enrol#<token>`. The token is in the fragment so it never reaches a server log;
 * it is read once and wiped from the address bar so it doesn't stay in history.
 */
export function AdminEnrol() {
  const enrol = useAdminEnrol();
  const navigate = useNavigate();
  // Read in the initializer (pure, so StrictMode's double call sees the same hash); wiped after mount.
  const [token] = useState(() => {
    const t = window.location.hash.slice(1);
    return TOKEN_RE.test(t) ? t : "";
  });
  useEffect(() => {
    if (window.location.hash) window.history.replaceState(null, "", window.location.pathname);
  }, []);

  return (
    <div className="auth-shell">
      <div className="auth-card">
        <div className="auth-brand">
          <BrandMark size="lg" />
          <div>
            <div className="auth-brand-title">Previa Admin</div>
            <div className="auth-brand-sub">Sumarg platform console</div>
          </div>
        </div>
        <h1 className="fs20 b">Set up your passkey</h1>
        <p className="mut fs13 mt8">
          Previa Admin uses passkeys only. Your device will ask for your fingerprint, face or screen
          lock; the passkey stays on the device (or your password manager). The link works once, for
          15 minutes.
        </p>
        {!token ? (
          <div className="mt16">
            <ErrorBanner message="This link is incomplete. Open the full link you were sent, or ask a superadmin for a new one." />
          </div>
        ) : !passkeysSupported() ? (
          <div className="mt16">
            <ErrorBanner message="This browser can't use passkeys. Use a current Chrome, Safari, Edge or Firefox." />
          </div>
        ) : (
          <div className="auth-form">
            {enrol.error && <ErrorBanner message={enrol.error.message} />}
            <button
              className="btn btn-primary btn-block"
              type="button"
              disabled={enrol.isPending}
              onClick={() =>
                enrol.mutate(token, { onSuccess: () => navigate("/admin", { replace: true }) })
              }
            >
              <Fingerprint size={16} aria-hidden="true" />
              {enrol.isPending ? "Waiting for your device…" : "Create passkey"}
            </button>
          </div>
        )}
      </div>
    </div>
  );
}
