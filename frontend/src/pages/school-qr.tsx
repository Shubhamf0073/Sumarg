import { ArrowLeft, Printer } from "lucide-react";
import qrcode from "qrcode-generator";
import { useMemo } from "react";
import { Link } from "react-router";
import { useMe } from "../api/auth";
import { useVocab } from "../lib/vocab";
import { PageHeader } from "../shell/ui";

/** The invite SMS's host (docs/15 DLT template); the printed QR must open the same whitelisted link. */
export const INVITE_ORIGIN = "https://sumarg.previasoftwares.com";

/** `/guardians/qr`: a printable poster with the school's QR for `/i/<school code>` (same link as the invite SMS).
 * It carries the school code only — nothing about students or parents — so any portal user may print it. */
export function SchoolQrPage() {
  const me = useMe();
  const v = useVocab();
  const school = me.data?.school;
  if (!school) return null;
  const url = `${INVITE_ORIGIN}/i/${school.code}`;

  return (
    <>
      <div className="no-print">
        <PageHeader
          title={`${v.dest} QR code`}
          subtitle="Put this up at the gate or send it with the circular."
          back={
            <Link className="page-back" to="/guardians">
              <ArrowLeft size={14} aria-hidden="true" />
              Guardians
            </Link>
          }
          actions={
            <button type="button" className="btn btn-primary" onClick={() => window.print()}>
              <Printer size={15} aria-hidden="true" />
              Print poster
            </button>
          }
        />
      </div>
      <section className="card card-pad qr-poster">
        <h2 className="fs22 b">{school.name}</h2>
        <p className="fs15 mt8 mut">
          {v.kind === "school"
            ? "Track your child's school bus with Sumarg"
            : "Track your campus bus with Sumarg"}
        </p>
        <Qr text={url} label={`QR code for ${url}`} />
        <p className="fs14">
          {v.dest} code <b className="fs20 m5">{school.code}</b>
        </p>
        <ol
          className="mt16 fs14"
          style={{
            display: "grid",
            gap: 8,
            paddingLeft: 22,
            textAlign: "left",
            color: "var(--ink-2)",
          }}
        >
          <li>Scan the code with your phone camera and install the app.</li>
          <li>
            Sign in with the {v.destLower} code and the mobile number registered with the{" "}
            {v.office.toLowerCase()}.
          </li>
          <li>Enter the 6-digit code we send you by SMS.</li>
        </ol>
        <p className="mut fs12 mt16 m5" style={{ wordBreak: "break-all" }}>
          {url}
        </p>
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
      style={{ display: "block", margin: "18px auto", maxWidth: "100%", height: "auto" }}
    >
      <rect width={cells.n} height={cells.n} fill="#fff" />
      <path d={cells.d} fill="#000" />
    </svg>
  );
}
