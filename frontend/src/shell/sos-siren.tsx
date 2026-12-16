import { useEffect, useRef, useState } from "react";
import { type OpenSos, useAcknowledgeAlert, useOpenSos } from "../api/alerts";
import { formatTime } from "../lib/dates";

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
export function SosSiren({ enabled }: { enabled: boolean }) {
  const open = useOpenSos(enabled);
  const ack = useAcknowledgeAlert();
  const items = open.data?.items ?? [];
  const blocked = useSiren(items.length > 0);

  if (items.length === 0) return null;
  return (
    <div
      role="alertdialog"
      aria-modal="true"
      aria-labelledby="sos-title"
      style={{
        position: "fixed",
        inset: 0,
        zIndex: 1000,
        background: "rgba(127, 29, 29, 0.92)",
        display: "grid",
        placeItems: "center",
        padding: 24,
      }}
    >
      <div className="card" style={{ maxWidth: 560, width: "100%", border: "3px solid #dc2626" }}>
        <h2 id="sos-title" style={{ color: "#dc2626", marginTop: 0 }}>
          SOS — {items.length === 1 ? "a bus needs help" : `${items.length} buses need help`}
        </h2>
        {blocked && (
          <p className="mut">
            Click anywhere on this page to turn the siren sound on.
          </p>
        )}
        {ack.error && <p role="alert">{ack.error.message}</p>}
        {items.map((s) => (
          <div
            key={s.id}
            style={{ borderTop: "1px solid #e5e7eb", padding: "12px 0", display: "grid", gap: 4 }}
          >
            <strong>
              {s.bus ?? "No bus"}
              {s.route ? ` (${s.route})` : ""} at {formatTime(s.at)}
            </strong>
            <span>
              {s.source === "driver_app"
                ? `From the driver app${s.raised_by ? ` by ${s.raised_by}` : ""}`
                : "From the bus unit's SOS button"}
            </span>
            <span className="mut">{where(s)}</span>
            {s.cleared_at && (
              <span className="mut">
                Cleared at the unit {formatTime(s.cleared_at)} — still needs acknowledging
              </span>
            )}
            <div style={{ display: "flex", gap: 8, marginTop: 4 }}>
              {s.lat != null && s.lon != null && (
                <a
                  className="btn btn-sm btn-outline"
                  href={`https://www.google.com/maps?q=${s.lat},${s.lon}`}
                  target="_blank"
                  rel="noreferrer"
                >
                  Open map
                </a>
              )}
              <button
                type="button"
                className="btn btn-sm"
                disabled={ack.isPending}
                onClick={() => ack.mutate(s.id)}
              >
                Acknowledge
              </button>
            </div>
          </div>
        ))}
        <p className="mut" style={{ marginBottom: 0 }}>
          Call the driver. Parents are not told automatically.
        </p>
      </div>
    </div>
  );
}
