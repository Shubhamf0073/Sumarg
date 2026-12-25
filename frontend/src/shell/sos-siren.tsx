import { ExternalLink, Siren } from "lucide-react";
import { useEffect, useRef, useState } from "react";
import { type OpenSos, useAcknowledgeAlert, useOpenSos } from "../api/alerts";
import { formatTime } from "../lib/dates";
import { ErrorBanner } from "./ui";

/**
 * A two-tone siren from the Web Audio API (no sound file). Browsers start audio only after a
 * click on the page, so `blocked` asks for one.
 */
function useSiren(on: boolean) {
  const ctx = useRef<AudioContext | null>(null);
  const [blocked, setBlocked] = useState(false);

  useEffect(() => {
    if (!on) return;
    const ac = ctx.current ?? new AudioContext();
    ctx.current = ac;
    const osc = ac.createOscillator();
    const gain = ac.createGain();
    osc.type = "square";
    gain.gain.value = 0.08;
    osc.connect(gain).connect(ac.destination);
    osc.start();
    let high = false;
    const flip = window.setInterval(() => {
      high = !high;
      osc.frequency.setValueAtTime(high ? 960 : 720, ac.currentTime);
    }, 450);
    const resume = () => {
      void ac.resume().then(() => setBlocked(ac.state !== "running"));
    };
    resume();
    setBlocked(ac.state !== "running");
    document.addEventListener("pointerdown", resume);
    return () => {
      window.clearInterval(flip);
      document.removeEventListener("pointerdown", resume);
      osc.stop();
      osc.disconnect();
    };
  }, [on]);

  return blocked;
}

function where(s: OpenSos): string {
  if (s.lat == null || s.lon == null) return "No position";
  const label =
    s.position === "bus" && s.pos_at ? `Bus's last fix ${formatTime(s.pos_at)}` : "Position";
  return `${label}: ${s.lat.toFixed(5)}, ${s.lon.toFixed(5)}`;
}

/**
 * Full-screen SOS alarm on every portal screen for `live` users (docs/05 §7): rings until each
 * open SOS of their scope is acknowledged. Acknowledging stops the repeating staff pushes too.
 */
export function SosSiren({ enabled, readOnly = false }: { enabled: boolean; readOnly?: boolean }) {
  const open = useOpenSos(enabled);
  const ack = useAcknowledgeAlert();
  const items = open.data?.items ?? [];
  const blocked = useSiren(items.length > 0);

  if (items.length === 0) return null;
  return (
    <div role="alertdialog" aria-modal="true" aria-labelledby="sos-title" className="sos-backdrop">
      <div className="card card-pad sos-dialog">
        <div className="row mb12" style={{ gap: 10 }}>
          <span
            className="kpi-ic"
            style={{
              background: "var(--red-0)",
              color: "var(--red)",
              width: 40,
              height: 40,
              borderRadius: 10,
            }}
            aria-hidden="true"
          >
            <Siren size={22} />
          </span>
          <h2 id="sos-title" className="fs20 b c-red">
            SOS — {items.length === 1 ? "a bus needs help" : `${items.length} buses need help`}
          </h2>
        </div>
        {blocked && (
          <ErrorBanner
            tone="warn"
            message="Click anywhere on this page to turn the siren sound on."
          />
        )}
        {ack.error && <ErrorBanner message={ack.error.message} />}
        <div className="feed-list">
          {items.map((s) => (
            <div key={s.id} className="feed-item" style={{ display: "grid", gap: 4 }}>
              <div className="b num">
                {s.bus ?? "No bus"}
                {s.route ? ` (${s.route})` : ""} at {formatTime(s.at)}
              </div>
              <div className="fs13">
                {s.source === "driver_app"
                  ? `From the driver app${s.raised_by ? ` by ${s.raised_by}` : ""}`
                  : "From the bus unit's SOS button"}
              </div>
              <div className="mut fs12 num">{where(s)}</div>
              {s.cleared_at && (
                <div className="mut fs12">
                  Cleared at the unit {formatTime(s.cleared_at)} — still needs acknowledging
                </div>
              )}
              <div className="row mt8" style={{ gap: 8, flexWrap: "wrap" }}>
                {s.lat != null && s.lon != null && (
                  <a
                    className="btn btn-sm btn-outline"
                    href={`https://www.google.com/maps?q=${s.lat},${s.lon}`}
                    target="_blank"
                    rel="noreferrer"
                  >
                    <ExternalLink size={14} aria-hidden="true" />
                    Open map
                  </a>
                )}
                {!readOnly && (
                  <button
                    type="button"
                    className="btn btn-sm btn-danger"
                    disabled={ack.isPending}
                    onClick={() => ack.mutate(s.id)}
                  >
                    Acknowledge
                  </button>
                )}
              </div>
            </div>
          ))}
        </div>
        <p className="mut fs13 mt12">Call the driver. Parents are not told automatically.</p>
      </div>
    </div>
  );
}
