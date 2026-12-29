import { Bell, VolumeX } from "lucide-react";
import { useEffect, useRef, useState, useSyncExternalStore } from "react";
import { useNavigate } from "react-router";
import { type OpenAlert, useOpenAlerts } from "../api/alerts";
import { useAckFromInbox } from "../api/inbox";
import { ALERT_KIND, isUrgent, SEVERITY_BADGE } from "../lib/alert-kinds";
import { formatDate, formatTime } from "../lib/dates";
import { ErrorBanner } from "./ui";

const SOUND_KEY = "sf_alert_sound";
const soundListeners = new Set<() => void>();
let soundMuted = readMuted();
let soundBlocked = false;
let soundUnlockFn: (() => void) | null = null;

function readMuted(): boolean {
  if (typeof window === "undefined") return false;
  try {
    return window.localStorage.getItem(SOUND_KEY) === "off";
  } catch {
    return false;
  }
}

function notifySound() {
  for (const fn of soundListeners) fn();
}

function subscribeSound(fn: () => void) {
  soundListeners.add(fn);
  return () => soundListeners.delete(fn);
}

function getSoundSnapshot() {
  return soundMuted ? "muted" : soundBlocked ? "blocked" : "on";
}

function setSoundMuted(next: boolean) {
  soundMuted = next;
  try {
    window.localStorage.setItem(SOUND_KEY, next ? "off" : "on");
  } catch {
    // Ignore storage errors in restricted browsing modes.
  }
  notifySound();
}

function setSoundBlocked(next: boolean) {
  if (soundBlocked === next) return;
  soundBlocked = next;
  notifySound();
}

/** Shared alert sound preference & browser audio-unlock state used by AlertBell and AlertsPage. */
export function useAlertSound() {
  const status = useSyncExternalStore(subscribeSound, getSoundSnapshot, () => "on");
  const toggle = () => {
    if (status === "on") {
      setSoundMuted(true);
      return;
    }
    setSoundMuted(false);
    soundUnlockFn?.();
  };
  return { status, enabled: status === "on", muted: status === "muted", blocked: status === "blocked", toggle };
}

/**
 * A short two-note chime from the Web Audio API (no sound file). Browsers start audio only after a click or a key
 * press on the page, and a tab that reloaded or reopened by itself counts as untouched. So the audio is checked as
 * soon as the portal loads (`blocked` shows a notice in the top bar until the first click or key press), and a
 * chime asked for before then plays at that first click or key press.
 */
function useChime(enabled: boolean) {
  const ctx = useRef<AudioContext | null>(null);
  const pending = useRef(false);
  const play = useRef<() => void>(() => {});
  const [blocked, setBlocked] = useState(false);
  const [chime] = useState(() => () => play.current());

  useEffect(() => {
    if (!enabled) return;
    const ac0 = new AudioContext();
    ctx.current = ac0;
    const sync = () => {
      const b = ac0.state !== "running";
      setBlocked(b);
      setSoundBlocked(b);
    };
    ac0.addEventListener("statechange", sync);
    sync();
    const sound = (ac: AudioContext) => {
      pending.current = false;
      [880, 1320].forEach((hz, i) => {
        const t = ac.currentTime + i * 0.18;
        const osc = ac.createOscillator();
        const gain = ac.createGain();
        osc.type = "sine";
        osc.frequency.value = hz;
        gain.gain.setValueAtTime(0.0001, t);
        gain.gain.exponentialRampToValueAtTime(0.2, t + 0.02);
        gain.gain.exponentialRampToValueAtTime(0.0001, t + 0.35);
        osc.connect(gain).connect(ac.destination);
        osc.start(t);
        osc.stop(t + 0.4);
      });
    };
    const unlock = () => {
      const ac = ctx.current;
      if (!ac) return;
      void ac.resume().then(() => {
        const b = ac.state !== "running";
        setBlocked(b);
        setSoundBlocked(b);
        if (ac.state === "running" && pending.current && !soundMuted) sound(ac);
      });
    };
    soundUnlockFn = () => {
      const ac = ctx.current ?? new AudioContext();
      ctx.current = ac;
      void ac.resume().then(() => {
        const b = ac.state !== "running";
        setBlocked(b);
        setSoundBlocked(b);
        if (ac.state === "running") sound(ac);
      });
    };
    document.addEventListener("pointerdown", unlock);
    document.addEventListener("keydown", unlock);
    play.current = () => {
      if (soundMuted) return;
      const ac = ctx.current ?? new AudioContext();
      ctx.current = ac;
      if (ac.state === "running") return sound(ac);
      pending.current = true;
      void ac.resume().then(() => {
        const b = ac.state !== "running";
        setBlocked(b);
        setSoundBlocked(b);
        if (ac.state === "running" && pending.current && !soundMuted) sound(ac);
      });
    };
    return () => {
      document.removeEventListener("pointerdown", unlock);
      document.removeEventListener("keydown", unlock);
      ac0.removeEventListener("statechange", sync);
      if (soundUnlockFn) soundUnlockFn = null;
      play.current = () => {};
      void ac0.close();
      ctx.current = null;
    };
  }, [enabled]);

  return { chime, blocked };
}

/**
 * Chimes once for each open high/critical alert not heard yet in this tab (human decision 2026-12-21), including
 * those already open when the portal loads. One chime per poll however many arrived.
 */
function useChimeOnNew(enabled: boolean, items: OpenAlert[] | undefined) {
  const heard = useRef(new Set<number>());
  const { chime, blocked } = useChime(enabled);
  useEffect(() => {
    if (!items) return;
    let fresh = false;
    for (const a of items) {
      if (!isUrgent(a.severity) || heard.current.has(a.id)) continue;
      heard.current.add(a.id);
      fresh = true;
    }
    if (fresh) chime();
  }, [items, chime]);
  return blocked;
}

function what(a: OpenAlert): string {
  const studentLabel =
    a.student?.label ??
    (a.students && a.students.length > 1 ? `${a.students.length} students` : undefined);
  const parts = [a.bus?.label, a.route?.label, studentLabel].filter(Boolean);
  return parts.length > 0 ? parts.join(" · ") : "School-wide";
}

/**
 * The notification bell in the portal's top bar for `live` users (M8R.28, docs/02 A36): the open alerts of their
 * scope with a count, a chime for new high/critical ones, acknowledge in place, and a way to the Alerts inbox.
 */
export function AlertBell({ enabled, readOnly }: { enabled: boolean; readOnly: boolean }) {
  const open = useOpenAlerts(enabled);
  const ack = useAckFromInbox();
  const navigate = useNavigate();
  const [shown, setShown] = useState(false);
  const box = useRef<HTMLDivElement>(null);
  const items = open.data?.items;
  const blocked = useChimeOnNew(enabled, items);
  const sound = useAlertSound();

  useEffect(() => {
    if (!shown) return;
    const away = (e: PointerEvent) => {
      if (box.current && !box.current.contains(e.target as Node)) setShown(false);
    };
    const esc = (e: KeyboardEvent) => e.key === "Escape" && setShown(false);
    document.addEventListener("pointerdown", away);
    document.addEventListener("keydown", esc);
    return () => {
      document.removeEventListener("pointerdown", away);
      document.removeEventListener("keydown", esc);
    };
  }, [shown]);

  if (!enabled) return null;
  const n = items?.length ?? 0;
  const count = open.data?.more ? `${n}+` : String(n);
  const urgent = items?.some((a) => isUrgent(a.severity)) ?? false;
  const go = () => {
    setShown(false);
    navigate("/alerts");
  };

  return (
    <div ref={box} style={{ position: "relative", display: "flex", alignItems: "center", gap: 6 }}>
      {(blocked || sound.muted) && (
        <button
          type="button"
          className="tb-audio-btn"
          title={
            sound.muted
              ? "Alert sounds are muted — click to turn them on"
              : "Alert sounds are off — browsers play sound only after a click on the page"
          }
          aria-label="Alert sounds are off — click to turn them on"
          onClick={sound.toggle}
        >
          <VolumeX size={14} aria-hidden="true" />
          <span>Sound off</span>
        </button>
      )}
      <button
        type="button"
        className="tb-ic"
        title={blocked ? "Alerts — click anywhere on the page to turn alert sounds on" : "Alerts"}
        aria-label={n > 0 ? `Alerts, ${count} open` : "Alerts, none open"}
        aria-haspopup="true"
        aria-expanded={shown}
        onClick={() => setShown((s) => !s)}
      >
        <Bell size={20} aria-hidden="true" />
        {n > 0 && <span className={urgent ? "n" : "n n-muted"}>{count}</span>}
      </button>
      {shown && (
        <div
          className="dd"
          style={{
            position: "absolute",
            top: 44,
            right: 0,
            width: "min(360px, calc(100vw - 24px))",
          }}
        >
          <div className="dd-h">
            <span>Open alerts</span>
            <span className="sp" />
            <button type="button" className="link fs12" onClick={go}>
              All alerts
            </button>
          </div>
          {blocked && (
            <div className="fs12 mut" style={{ padding: "0 14px 10px" }}>
              Click anywhere on the page to turn the alert sound on.
            </div>
          )}
          <div className="dd-sep" />
          {(open.error || ack.error) && (
            <div style={{ padding: "10px 14px 0" }}>
              {open.error && <ErrorBanner message={open.error.message} />}
              {ack.error && <ErrorBanner message={ack.error.message} />}
            </div>
          )}
          {items && n === 0 && (
            <div className="fs13 mut" style={{ padding: "20px 14px", textAlign: "center" }}>
              No open alerts.
            </div>
          )}
          <div style={{ maxHeight: 400, overflowY: "auto" }}>
            {items?.map((a) => (
              <div key={a.id} className="dd-i">
                <button type="button" onClick={go}>
                  <span className={SEVERITY_BADGE[a.severity]}>{ALERT_KIND[a.kind] ?? a.kind}</span>
                  <div className="sb6 fs13" style={{ marginTop: 5, color: "var(--ink)" }}>
                    {what(a)}
                  </div>
                  <div className="fs11 mut num" style={{ marginTop: 2 }}>
                    {formatDate(a.at)} · {formatTime(a.at)}
                  </div>
                </button>
                {!readOnly && (
                  <button
                    type="button"
                    className="btn btn-sm btn-outline"
                    disabled={ack.isPending}
                    onClick={() => ack.mutate(a.id)}
                  >
                    Acknowledge
                  </button>
                )}
              </div>
            ))}
          </div>
          {open.data?.more && (
            <div
              className="fs12 mut"
              style={{ padding: "8px 14px", background: "var(--surface-2)" }}
            >
              Showing the newest {n}. The rest are in All alerts.
            </div>
          )}
        </div>
      )}
    </div>
  );
}
