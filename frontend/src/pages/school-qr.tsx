import qrcode from "qrcode-generator";
import { useMemo } from "react";
import { Link } from "react-router";
import { useMe } from "../api/auth";

/** The invite SMS's host (docs/15 DLT template); the printed QR must open the same whitelisted link. */
export const INVITE_ORIGIN = "https://sumarg.previasoftwares.com";

/** `/guardians/qr`: a printable poster with the school's QR for `/i/<school code>` (same link as the invite SMS).
 * It carries the school code only — nothing about students or parents — so any portal user may print it. */
export function SchoolQrPage() {
  const me = useMe();
  const school = me.data?.school;
  if (!school) return null;
  const url = `${INVITE_ORIGIN}/i/${school.code}`;

  return (
    <>
      <div className="row no-print" style={{ alignItems: "center", marginBottom: 16 }}>
        <h1 className="fs20 b">School QR code</h1>
        <span className="sp" />
        <Link className="btn btn-sm btn-outline" to="/guardians">
          Back
        </Link>
        <button type="button" className="btn btn-sm btn-primary" onClick={() => window.print()}>
          Print
        </button>
      </div>
      <p className="mut mb12 no-print">
        Put this up at the gate or send it with the circular. Parents scan it, install the app and
        sign in with the mobile number they gave the school.
      </p>
      <section
        className="card qr-poster"
        style={{ maxWidth: 520, margin: "0 auto", textAlign: "center" }}
      >
        <h2 className="fs22 b">{school.name}</h2>
        <p className="fs16 mt8">Track your child's school bus with Sumarg</p>
        <Qr text={url} label={`QR code for ${url}`} />
        <p className="fs14">
          School code <b className="fs20">{school.code}</b>
        </p>
        <ol
          className="mt16"
          style={{ display: "grid", gap: 6, paddingLeft: 20, textAlign: "left" }}
        >
          <li>Scan the code with your phone camera and install the app.</li>
          <li>Sign in with the school code and the mobile number you gave the school.</li>
          <li>Enter the 6-digit code we send you by SMS.</li>
        </ol>
        <p className="mut fs12 mt16">{url}</p>
      </section>
    </>
  );
}

/** QR as SVG cells (no HTML strings); 4-module quiet zone, error correction M. */
export function Qr({ text, label }: { text: string; label: string }) {
  const cells = useMemo(() => {
    const qr = qrcode(0, "M");
    qr.addData(text);
    qr.make();
    const n = qr.getModuleCount();
    let d = "";
    for (let r = 0; r < n; r++)
      for (let c = 0; c < n; c++) if (qr.isDark(r, c)) d += `M${c + 4} ${r + 4}h1v1h-1z`;
    return { n: n + 8, d };
  }, [text]);

  return (
    <svg
      role="img"
      aria-label={label}
      viewBox={`0 0 ${cells.n} ${cells.n}`}
      width={280}
      height={280}
      shapeRendering="crispEdges"
      style={{ display: "block", margin: "16px auto" }}
    >
      <rect width={cells.n} height={cells.n} fill="#fff" />
      <path d={cells.d} fill="#000" />
    </svg>
  );
}
