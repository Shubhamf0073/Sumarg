import { useParams } from "react-router";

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
    <div className="card" style={{ maxWidth: 420, margin: "64px auto" }}>
      <h1 className="fs20 b">Sumarg: School Bus Tracker</h1>
      {!code ? (
        <p role="alert" className="mt16">
          This link is incomplete. Open it again from the SMS or scan the school's QR code.
        </p>
      ) : (
        <>
          <p className="mut mt8">
            Your school uses Sumarg to show you where your child's bus is and when they board and
            get off.
          </p>
          <ol className="mt16" style={{ display: "grid", gap: 8, paddingLeft: 20 }}>
            <li>Install the app.</li>
            <li>
              Sign in with school code <b>{code}</b> and the mobile number you gave the school.
            </li>
            <li>Enter the 6-digit code we send you by SMS.</li>
          </ol>
          <a className="btn btn-primary btn-block mt16" href={PLAY_URL} rel="noopener noreferrer">
            Get it on Google Play
          </a>
          <p className="mut mt8">iPhone app: coming soon.</p>
        </>
      )}
      <p className="mut mt16">by Previa Softwares</p>
    </div>
  );
}
