import { currentFeatures } from "../features";
import type { StringKey } from "../i18n";

/** Business times are IST (UTC+05:30, no DST); the phone's own time zone doesn't matter. */
const IST_MS = (5 * 60 + 30) * 60 * 1000;

function pad(n: number): string {
  return n < 10 ? `0${n}` : String(n);
}

/** RFC 3339 → "07:42" in IST; "" for null or a bad value. */
export function istTime(at: string | null | undefined): string {
  if (!at) return "";
  const ms = Date.parse(at);
  if (Number.isNaN(ms)) return "";
  const d = new Date(ms + IST_MS);
  return `${pad(d.getUTCHours())}:${pad(d.getUTCMinutes())}`;
}

/** RFC 3339 → "2026-12-17" in IST. */
export function istDate(at: string | null | undefined): string {
  if (!at) return "";
  const ms = Date.parse(at);
  if (Number.isNaN(ms)) return "";
  return new Date(ms + IST_MS).toISOString().slice(0, 10);
}

/** "2026-12-17" + n days → "2026-12-18" (calendar arithmetic, no time zone). */
export function addDays(date: string, n: number): string {
  const ms = Date.parse(`${date}T00:00:00Z`);
  return new Date(ms + n * 86_400_000).toISOString().slice(0, 10);
}

/** Minutes from `now` until `at`, rounded up, never below 0; null for null. */
export function minutesUntil(at: string | null | undefined, now: number): number | null {
  if (!at) return null;
  const ms = Date.parse(at);
  if (Number.isNaN(ms)) return null;
  return Math.max(0, Math.ceil((ms - now) / 60_000));
}

type TodayTrip = {
  status: "scheduled" | "started" | "completed" | "cancelled" | "none";
  absent: boolean;
  boarded_at: string | null;
  alighted_at: string | null;
};

/** One line for a child's trip today, most telling fact first. */
export function tripStateKey(trip: TodayTrip): StringKey {
  if (trip.absent) return "trip.absent";
  if (trip.status === "none") return "trip.none";
  if (trip.status === "cancelled") return "trip.cancelled";
  if (trip.alighted_at) return "trip.alighted";
  if (trip.boarded_at) return "trip.onBoard";
  if (trip.status === "started") return "trip.running";
  if (trip.status === "completed") return "trip.completed";
  return "trip.scheduled";
}

/** Error codes the app's screens (parent and crew) show as one translated line; anything else is a network/server failure. */
const ERRORS: Record<string, StringKey> = {
  absence_cutoff: "err.absenceCutoff",
  absence_exists: "err.absenceExists",
  date_invalid: "err.dateInvalid",
  request_open: "err.requestOpen",
  value_invalid: "err.valueInvalid",
  validation_failed: "err.valueInvalid",
  tenant_read_only: "err.readOnly",
  not_found: "err.notFound",
  no_trip: "live.noTrip",
  trip_not_started: "err.tripNotStarted",
  trip_not_today: "err.tripNotToday",
  trip_not_scheduled: "err.tripNotScheduled",
  inspection_required: "err.inspectionRequired",
  inspection_failed: "err.inspectionFailed",
  trip_running: "err.tripRunning",
  not_on_roster: "err.notOnRoster",
  qr_invalid: "err.qrInvalid",
  photo_invalid: "err.photoInvalid",
  alert_resolved: "err.alertResolved",
};

export function errorKey(code: string | undefined): StringKey {
  return (code && ERRORS[code]) || "auth.err.network";
}

/** Decodes a Google encoded polyline (precision 5) into map coordinates. */
export function decodePolyline(encoded: string): { latitude: number; longitude: number }[] {
  const out: { latitude: number; longitude: number }[] = [];
  let i = 0;
  let lat = 0;
  let lon = 0;
  const next = (): number | null => {
    let result = 0;
    let shift = 0;
    let b: number;
    do {
      if (i >= encoded.length) return null;
      b = encoded.charCodeAt(i++) - 63;
      result |= (b & 0x1f) << shift;
      shift += 5;
    } while (b >= 0x20);
    return result & 1 ? ~(result >> 1) : result >> 1;
  };
  while (i < encoded.length) {
    const dLat = next();
    const dLon = next();
    if (dLat === null || dLon === null) break; // truncated: keep what decoded
    lat += dLat;
    lon += dLon;
    out.push({ latitude: lat / 1e5, longitude: lon / 1e5 });
  }
  return out;
}

/** Where a notification's deep link goes in the parent app; null = nowhere (just read it). */
export function deepLink(
  data: Record<string, unknown>,
  live = currentFeatures().live_location,
): { pathname: string; params?: Record<string, string> } | null {
  const id = (k: string) => {
    const v = data[k];
    return typeof v === "number" || (typeof v === "string" && /^\d+$/.test(v)) ? String(v) : null;
  };
  switch (data.screen) {
    case "tracking": {
      // Pushes name the trip; the tracking screen finds its route in today's trips. No live map until M8R.2: the
      // trip's timeline, else home.
      const trip = id("trip_id");
      if (!live)
        return trip
          ? { pathname: "/(parent)/trip/[id]", params: { id: trip } }
          : { pathname: "/(parent)/parent-home" };
      return trip
        ? { pathname: "/(parent)/tracking", params: { trip_id: trip } }
        : { pathname: "/(parent)/tracking" };
    }
    case "trip": {
      const trip = id("trip_id");
      return trip ? { pathname: "/(parent)/trip/[id]", params: { id: trip } } : null;
    }
    case "child": {
      const child = id("student_id");
      return child ? { pathname: "/(parent)/child/[id]", params: { id: child } } : null;
    }
    case "home":
      return { pathname: "/(parent)/parent-home" };
    case "requests":
      // A request approved or declined (M6.1): the list shows every child's requests.
      return { pathname: "/(parent)/requests" };
    default:
      return null;
  }
}

/** Dates an absence can be marked for: today (IST, from `/parent/home`) and the next 30 days (docs/04). */
export function absenceDates(today: string): string[] {
  return Array.from({ length: 31 }, (_, i) => addDays(today, i));
}

/** Route start "07:10" + a stop's planned offset in seconds → "07:32" (wraps past midnight). */
export function plannedAt(start: string, offsetS: number): string {
  const [h = 0, m = 0] = start.split(":").map(Number);
  const total = (((h * 60 + m + Math.round(offsetS / 60)) % 1440) + 1440) % 1440;
  return `${pad(Math.floor(total / 60))}:${pad(total % 60)}`;
}
