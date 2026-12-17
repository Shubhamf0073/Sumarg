import type { CrewStudent, CrewTrip } from "../api/crew";

/**
 * An Idempotency-Key (8–64 of A-Za-z0-9_-). Made once per action the crew starts (one mark, one SOS press, one
 * report) and reused if that same action is retried, so the server records it once. Not a secret.
 */
export function newKey(now: number = Date.now(), rand: () => number = Math.random): string {
  let r = "";
  for (let i = 0; i < 12; i++) r += Math.floor(rand() * 36).toString(36);
  return `${now.toString(36)}-${r}`;
}

/** The trip the Trip tab opens: the one asked for, else the running one, else the next not finished, else the first. */
export function pickTrip(trips: readonly CrewTrip[], wanted?: number): CrewTrip | undefined {
  if (wanted) {
    const w = trips.find((t) => t.id === wanted);
    if (w) return w;
  }
  return (
    trips.find((t) => t.status === "started") ??
    trips.find((t) => t.status === "scheduled") ??
    trips[0]
  );
}

/** Every student of the trip: stop by stop in route order, then those with no stop. */
export function rosterOf(t: CrewTrip): CrewStudent[] {
  return [...(t.stops ?? []).flatMap((s) => s.students ?? []), ...(t.off_stop ?? [])];
}

/** Where a child is on this trip, for the row's badge. */
export type Place = "on" | "off" | "absent" | "waiting";

export function placeOf(s: CrewStudent): Place {
  if (s.last?.kind === "board") return "on";
  if (s.last?.kind === "alight") return "off";
  return s.absent ? "absent" : "waiting";
}

/** Counts for the trip header: on the bus now, dropped, still to pick up (absent children not counted). */
export function tally(t: CrewTrip): { on: number; off: number; waiting: number; absent: number } {
  const n = { on: 0, off: 0, waiting: 0, absent: 0 };
  for (const s of rosterOf(t)) n[placeOf(s)]++;
  return n;
}

/** What the driver may do now on the trip (attendants mark and press SOS only; the server enforces it too). */
export function actions(t: CrewTrip): {
  inspect: boolean;
  start: boolean;
  end: boolean;
  mark: boolean;
} {
  const driver = t.role === "driver";
  const scheduled = t.status === "scheduled";
  return {
    inspect: driver && scheduled,
    start: driver && scheduled && (t.inspection_ok === true || t.inspection_overridden),
    end: driver && t.status === "started",
    mark: t.status === "started",
  };
}

/** S11: an incident photo is at most 64 KB. A base64 string of n chars holds about n·3/4 bytes. */
export const MAX_PHOTO_BYTES = 64 * 1024;

export function base64Bytes(b64: string): number {
  const pad = b64.endsWith("==") ? 2 : b64.endsWith("=") ? 1 : 0;
  return Math.floor((b64.length * 3) / 4) - pad;
}

/** Picture qualities to try, best first, until a photo fits in 64 KB. */
export const PHOTO_QUALITIES = [0.5, 0.3, 0.15, 0.05] as const;

/** The smallest picture size the camera offers at least 480 px wide ("640x480"), else its smallest. */
export function smallPictureSize(sizes: readonly string[]): string | undefined {
  const dims = sizes
    .map((s) => {
      const [w, h] = s.split("x").map(Number);
      return { s, w: Math.max(w || 0, h || 0), area: (w || 0) * (h || 0) };
    })
    .filter((d) => d.area > 0)
    .sort((a, b) => a.area - b.area);
  return (dims.find((d) => d.w >= 480) ?? dims[0])?.s;
}
