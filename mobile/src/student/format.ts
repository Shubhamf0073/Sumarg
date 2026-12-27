/** IST (UTC+05:30, no DST) helpers and push routing for the student console. */
const IST_MS = (5 * 60 + 30) * 60 * 1000;
const MONTHS = ["Jan", "Feb", "Mar", "Apr", "May", "Jun", "Jul", "Aug", "Sep", "Oct", "Nov", "Dec"];

function pad(n: number): string {
  return n < 10 ? `0${n}` : String(n);
}

/** Server-to-device clock offset in ms so the live pass always tracks verified server IST time. */
export function computeClockOffsetMs(
  serverTimeIso: string | null | undefined,
  localNowMs: number,
): number {
  if (!serverTimeIso) return 0;
  const serverMs = Date.parse(serverTimeIso);
  if (Number.isNaN(serverMs)) return 0;
  return serverMs - localNowMs;
}

/** "HH:MM:SS IST · DD MMM YYYY" from a UTC epoch timestamp (adjusted by server clock offset). */
export function istLiveStamp(utcMs: number): string {
  const d = new Date(utcMs + IST_MS);
  const hh = pad(d.getUTCHours());
  const mm = pad(d.getUTCMinutes());
  const ss = pad(d.getUTCSeconds());
  const dd = pad(d.getUTCDate());
  const mon = MONTHS[d.getUTCMonth()] ?? "Jan";
  const yyyy = d.getUTCFullYear();
  return `${hh}:${mm}:${ss} IST · ${dd} ${mon} ${yyyy}`;
}

export type RideStage =
  | "scheduled"
  | "in_transit"
  | "boarded"
  | "completed"
  | "absent"
  | "cancelled"
  | "none";

type StageableTrip = {
  stage?: RideStage;
  status: "scheduled" | "started" | "completed" | "cancelled" | "none";
  absent: boolean;
  boarded_at: string | null;
  alighted_at: string | null;
};

/** Uses the server-derived `stage` when present, or falls back cleanly from trip flags (backward compatible). */
export function resolveStage(trip: StageableTrip): RideStage {
  if (trip.stage) return trip.stage;
  if (trip.absent) return "absent";
  if (trip.status === "none") return "none";
  if (trip.status === "cancelled") return "cancelled";
  if (trip.alighted_at || trip.status === "completed") return "completed";
  if (trip.boarded_at) return "boarded";
  if (trip.status === "started") return "in_transit";
  return "scheduled";
}

const STAGE_RANK: Record<RideStage, number> = {
  boarded: 0,
  in_transit: 1,
  scheduled: 2,
  absent: 3,
  completed: 4,
  cancelled: 5,
  none: 6,
};

/** Picks the most actionable ride leg for the Hero Live Ride Card. */
export function pickHeroTrip<T extends StageableTrip>(trips: readonly T[] | null | undefined): T | null {
  if (!trips || trips.length === 0) return null;
  let best: T | null = null;
  let bestRank = Number.POSITIVE_INFINITY;
  for (const tr of trips) {
    const rank = STAGE_RANK[resolveStage(tr)];
    if (rank < bestRank) {
      best = tr;
      bestRank = rank;
    }
  }
  return best;
}

/** Where a tapped push opens for a signed-in student; ignores parent/staff-only screens. */
export function studentDeepLink(
  data: Record<string, unknown>,
): { pathname: string; params?: Record<string, string> } | null {
  switch (data.screen) {
    case "home":
    case "trip":
    case "tracking":
    case "student":
      return { pathname: "/(student)/student-home" };
    case "pass":
    case "bus_pass":
      return { pathname: "/(student)/student-pass" };
    case "notices":
    case "notifications":
    case "announcement":
    case "announcements":
      return { pathname: "/(student)/student-notices" };
    default:
      return null;
  }
}
