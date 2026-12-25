import { Smartphone } from "lucide-react";
import { useParams } from "react-router";
import { BrandMark, ErrorBanner } from "../shell/ui";

/** Store listing of the parent app (mobile/app.json android.package). No iOS listing yet. */
const PLAY_URL = "https://play.google.com/store/apps/details?id=com.previasoftwares.sumarg";

/** Same rule as tenants.code (docs/schema.sql). */
const CODE = /^[a-z0-9-]{3,30}$/;

/** `/i/<school code>`: the page the invite SMS and QR open. Public and static — it carries only the school code
 * (no per-guardian token) and asks the server nothing, so it reveals nothing about the school or its parents. */
export function InvitePage() {
  const raw = (useParams().code ?? "").toLowerCase();
  const code = CODE.test(raw) ? raw : "";

  return (
    <div className="auth-shell">
      <div className="auth-card">
        <div className="auth-brand">
          <BrandMark size="lg" />
          <div>
            <div className="auth-brand-title">Sumarg</div>
            <div className="auth-brand-sub">School Bus Tracker</div>
          </div>
        </div>
        <h1 className="fs20 b">Parent app invite</h1>
        {!code ? (
          <div className="mt16">
            <ErrorBanner message="This link is incomplete. Open it again from the SMS or scan the school's QR code." />
          </div>
        ) : (
          <>
            <p className="mut fs13 mt8">
              Your school uses Sumarg to show you where your child's bus is and when they board and
              get off.
            </p>
            <ol
              className="mt16 fs13"
              style={{ display: "grid", gap: 8, paddingLeft: 20, color: "var(--ink-2)" }}
            >
              <li>Install the app on your phone.</li>
              <li>
                Sign in with school code <b className="m5">{code}</b> and the mobile number you gave
                the school.
              </li>
              <li>Enter the 6-digit code we send you by SMS.</li>
            </ol>
            <a className="btn btn-primary btn-block mt16" href={PLAY_URL} rel="noopener noreferrer">
              <Smartphone size={16} aria-hidden="true" />
              Get it on Google Play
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
