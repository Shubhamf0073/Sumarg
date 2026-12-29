import { Smartphone } from "lucide-react";
import { useParams } from "react-router";
import { BrandMark, ErrorBanner } from "../shell/ui";

/** Store listing of the parent app (mobile/app.json android.package). No iOS listing yet. */
const PLAY_URL = "https://play.google.com/store/apps/details?id=com.previasoftwares.sumarg";
const STAGING_APK_URL =
  "https://expo.dev/accounts/previasoftwares-in/projects/sumarg/builds/4995e763-756f-405a-92de-db1a8973e897";

function androidInstallUrl(): { href: string; label: string } {
  const isStaging =
    typeof window !== "undefined" && window.location.hostname.startsWith("staging-");
  if (isStaging) {
    return { href: STAGING_APK_URL, label: "Download Android Staging APK" };
  }
  return { href: PLAY_URL, label: "Get it on Google Play" };
}

/** Same rule as tenants.code (docs/schema.sql). */
const CODE = /^[a-z0-9-]{3,30}$/;

/** `/i/<school code>`: the page the invite SMS and QR open. Public and static — it carries only the school code
 * (no per-guardian token) and asks the server nothing, so it reveals nothing about the school or its parents. */
export function InvitePage() {
  const raw = (useParams().code ?? "").toLowerCase();
  const code = CODE.test(raw) ? raw : "";
  const androidInstall = androidInstallUrl();

  return (
    <div className="auth-shell">
      <div className="auth-card">
        <div className="auth-brand">
          <BrandMark size="lg" />
          <div>
            <div className="auth-brand-title">Sumarg</div>
            <div className="auth-brand-sub">Campus &amp; Bus Safety</div>
          </div>
        </div>
        <h1 className="fs20 b">Transport app invite</h1>
        {!code ? (
          <div className="mt16">
            <ErrorBanner message="This link is incomplete. Open it again from the SMS or scan the campus QR code." />
          </div>
        ) : (
          <>
            <p className="mut fs13 mt8">
              Your campus uses Sumarg to show live bus updates and boarding alerts.
            </p>
            <ol
              className="mt16 fs13"
              style={{ display: "grid", gap: 8, paddingLeft: 20, color: "var(--ink-2)" }}
            >
              <li>Install the app on your phone.</li>
              <li>
                Sign in with campus / institution code <b className="m5">{code}</b> and the mobile
                number registered with the office.
              </li>
              <li>Enter the 6-digit code we send you by SMS.</li>
            </ol>
            <a
              className="btn btn-primary btn-block mt16"
              href={androidInstall.href}
              rel="noopener noreferrer"
            >
              <Smartphone size={16} aria-hidden="true" />
              {androidInstall.label}
            </a>
            <p className="mut fs12 mt8" style={{ textAlign: "center" }}>
              iPhone app: coming soon.
            </p>
          </>
        )}
        <p className="mut fs12 mt16" style={{ textAlign: "center" }}>
          by Previa Softwares
        </p>
      </div>
    </div>
  );
}
