import * as Location from "expo-location";
import * as SecureStore from "expo-secure-store";
import * as TaskManager from "expo-task-manager";
import { BASE_URL, timedFetch } from "../api/client";
import { t } from "../i18n";
import { installId } from "../session/install";
import type { Session } from "../session/principal";
import { clearSession } from "../session/store";

/** Top-level Expo TaskManager task name for crew running-trip GPS (M8R.30, docs/02 A38, docs/09 V39). */
export const CREW_TRIP_LOCATION_TASK = "sumarg-crew-trip-location";

const SESSION_KEY = "sumarg.session";
const ACTIVE_TRIP_KEY = "sumarg.crew.activeTrip";
const PENDING_FIXES_KEY = "sumarg.crew.pendingFixes";

export const LOCATION_TIME_INTERVAL_MS = 30_000;
/** Strictly below the 30 m minimum campus geofence_m in docs/schema.sql so iOS distanceFilter fires inside campus. */
export const LOCATION_DISTANCE_INTERVAL_M = 20;
export const MAX_ACCURACY_M = 200;
export const MAX_FIXES_PER_BATCH = 20;

export type CrewFixPayload = {
  at: string;
  lat: number;
  lon: number;
  accuracy_m?: number;
};

type StoredTrip = { tripId: number; token: string };
type PendingBatch = { tripId: number; token: string; fixes: CrewFixPayload[] };

function parseCrewSession(raw: string | null): { token: string } | null {
  if (!raw) return null;
  try {
    const v = JSON.parse(raw) as Partial<Session>;
    if (typeof v.token === "string" && v.principal === "driver" && !v.mustChangePin) {
      return { token: v.token };
    }
  } catch {
    // ignore corrupt value
  }
  return null;
}

function parseActiveTrip(raw: string | null): StoredTrip | null {
  if (!raw) return null;
  try {
    const v = JSON.parse(raw) as Partial<StoredTrip>;
    if (
      typeof v.tripId === "number" &&
      Number.isInteger(v.tripId) &&
      v.tripId > 0 &&
      typeof v.token === "string" &&
      v.token.length > 0
    ) {
      return { tripId: v.tripId, token: v.token };
    }
  } catch {
    // ignore corrupt value
  }
  return null;
}

/** Converts Expo location samples into validated API fixes (drops null-island and coarse > 200 m samples). */
export function buildCrewFixes(locations: Location.LocationObject[]): CrewFixPayload[] {
  const out: CrewFixPayload[] = [];
  for (const loc of locations) {
    const lat = loc.coords?.latitude;
    const lon = loc.coords?.longitude;
    const acc = loc.coords?.accuracy;
    if (
      typeof lat !== "number" ||
      typeof lon !== "number" ||
      !Number.isFinite(lat) ||
      !Number.isFinite(lon) ||
      (lat === 0 && lon === 0) ||
      lat < -90 ||
      lat > 90 ||
      lon < -180 ||
      lon > 180
    ) {
      continue;
    }
    if (typeof acc === "number" && (!Number.isFinite(acc) || acc < 0 || acc > MAX_ACCURACY_M)) {
      continue;
    }
    const ts =
      typeof loc.timestamp === "number" && Number.isFinite(loc.timestamp) && loc.timestamp > 0
        ? loc.timestamp
        : Date.now();
    out.push({
      at: new Date(ts).toISOString(),
      lat,
      lon,
      ...(typeof acc === "number" ? { accuracy_m: acc } : {}),
    });
  }
  return out.length > MAX_FIXES_PER_BATCH ? out.slice(-MAX_FIXES_PER_BATCH) : out;
}

function parsePendingBatch(raw: string | null, tripId: number, token: string): CrewFixPayload[] {
  if (!raw) return [];
  try {
    const v = JSON.parse(raw) as Partial<PendingBatch>;
    if (v.tripId === tripId && v.token === token && Array.isArray(v.fixes)) {
      return v.fixes.slice(-MAX_FIXES_PER_BATCH);
    }
  } catch {
    // ignore corrupt value
  }
  return [];
}

function mergePendingFixes(pending: CrewFixPayload[], fresh: CrewFixPayload[]): CrewFixPayload[] {
  const byAt = new Map<string, CrewFixPayload>();
  for (const f of [...pending, ...fresh]) {
    byAt.set(f.at, f);
  }
  const merged = Array.from(byAt.values()).sort((a, b) => a.at.localeCompare(b.at));
  return merged.length > MAX_FIXES_PER_BATCH ? merged.slice(-MAX_FIXES_PER_BATCH) : merged;
}

export type BackgroundDeps = {
  getItem: (key: string) => Promise<string | null>;
  setItem?: (key: string, value: string) => Promise<void>;
  deleteItem?: (key: string) => Promise<void>;
  getInstallId: () => Promise<string>;
  fetchFn: (input: Request) => Promise<Response>;
  stopTask: () => Promise<void>;
  dropSession: () => Promise<void>;
  baseUrl?: string;
};

const defaultBgDeps: BackgroundDeps = {
  getItem: (k) => SecureStore.getItemAsync(k),
  setItem: (k, v) => SecureStore.setItemAsync(k, v),
  deleteItem: (k) => SecureStore.deleteItemAsync(k),
  getInstallId: installId,
  fetchFn: (input) => timedFetch()(input),
  stopTask: () => stopCrewTripLocation(),
  dropSession: clearSession,
  baseUrl: BASE_URL,
};

/**
 * Headless background task body: verifies an active crew session (rotated PIN) and active trip id in SecureStore,
 * merges any buffered fixes from transient 4G dropouts, posts to POST /api/crew/trips/{id}/positions, and stops
 * immediately on 401/404/409 or when the session/trip is gone.
 */
export async function handleCrewLocationUpdate(
  locations: Location.LocationObject[],
  deps: BackgroundDeps = defaultBgDeps,
): Promise<void> {
  const session = parseCrewSession(await deps.getItem(SESSION_KEY).catch(() => null));
  const active = parseActiveTrip(await deps.getItem(ACTIVE_TRIP_KEY).catch(() => null));
  if (!session || !active || active.token !== session.token) {
    await deps.stopTask();
    return;
  }
  const tripId = active.tripId;
  const pending = parsePendingBatch(
    await deps.getItem(PENDING_FIXES_KEY).catch(() => null),
    tripId,
    session.token,
  );
  const fixes = mergePendingFixes(pending, buildCrewFixes(locations));
  if (fixes.length === 0) return;

  const savePending = async () => {
    if (!deps.setItem) return;
    await deps
      .setItem(
        PENDING_FIXES_KEY,
        JSON.stringify({ tripId, token: session.token, fixes } satisfies PendingBatch),
      )
      .catch(() => undefined);
  };
  const clearPending = async () => {
    if (!deps.deleteItem) return;
    await deps.deleteItem(PENDING_FIXES_KEY).catch(() => undefined);
  };

  let inst: string;
  try {
    inst = await deps.getInstallId();
  } catch {
    await savePending();
    return;
  }
  const url = `${deps.baseUrl ?? BASE_URL}/api/crew/trips/${tripId}/positions`;
  const req = new Request(url, {
    method: "POST",
    headers: {
      Authorization: `Bearer ${session.token}`,
      "X-Install-Id": inst,
      "Content-Type": "application/json",
    },
    body: JSON.stringify({ fixes }),
  });

  try {
    const res = await deps.fetchFn(req);
    if (res.status >= 200 && res.status < 300) {
      await clearPending();
      return;
    }
    if (res.status === 401) {
      await clearPending();
      await deps.stopTask();
      await deps.dropSession();
      return;
    }
    if (res.status === 403 || res.status === 404 || res.status === 409 || res.status === 423) {
      // Terminal authorization or trip-state denial (PIN reset, role change, suspended/closed school, ended trip).
      await clearPending();
      await deps.stopTask();
      return;
    }
    // Transient server error (429 / 5xx): keep bounded buffer for next retry.
    await savePending();
  } catch {
    // Offline or 20 s stalled request: preserve fixes so campus arrival is not lost on 4G dropout.
    await savePending();
  }
}

// Serialise startCrewTripLocation and stopCrewTripLocation so back-to-back trip transitions cannot interleave
// hasStartedLocationUpdatesAsync / stopLocationUpdatesAsync and kill tracking for the newly started trip.
let lifecycleChain: Promise<unknown> = Promise.resolve();

function serializeLifecycle<T>(fn: () => Promise<T>): Promise<T> {
  const next = lifecycleChain.then(fn, fn);
  lifecycleChain = next.catch(() => undefined);
  return next;
}

/** Persists the running trip id and starts OS background location updates when Always permission is granted. */
export function startCrewTripLocation(
  tripId: number,
): Promise<"background" | "foreground" | "denied"> {
  return serializeLifecycle(async () => {
    const fg = await Location.getForegroundPermissionsAsync();
    if (!fg.granted) {
      await stopCrewTripLocationUnsafe();
      return "denied";
    }
    let sessionRaw: string | null = null;
    try {
      sessionRaw = await SecureStore.getItemAsync(SESSION_KEY);
    } catch {
      sessionRaw = null;
    }
    const session = parseCrewSession(sessionRaw);
    if (!session) {
      await stopCrewTripLocationUnsafe();
      return "denied";
    }
    let prevTripRaw: string | null = null;
    try {
      prevTripRaw = await SecureStore.getItemAsync(ACTIVE_TRIP_KEY);
    } catch {
      prevTripRaw = null;
    }
    const prevTrip = parseActiveTrip(prevTripRaw);
    if (prevTrip !== null && (prevTrip.tripId !== tripId || prevTrip.token !== session.token)) {
      try {
        await SecureStore.deleteItemAsync(PENDING_FIXES_KEY);
      } catch {
        // ignore missing key
      }
    }
    await SecureStore.setItemAsync(
      ACTIVE_TRIP_KEY,
      JSON.stringify({ tripId, token: session.token } satisfies StoredTrip),
    );

    const bg = await Location.getBackgroundPermissionsAsync();
    if (!bg.granted) {
      // Stop any leftover OS background task; caller may use foreground-only watcher while screen stays open.
      await stopBackgroundUpdatesOnly();
      return "foreground";
    }

    const running = await Location.hasStartedLocationUpdatesAsync(CREW_TRIP_LOCATION_TASK).catch(
      () => false,
    );
    if (!running) {
      await Location.startLocationUpdatesAsync(CREW_TRIP_LOCATION_TASK, {
        accuracy: Location.Accuracy.High,
        timeInterval: LOCATION_TIME_INTERVAL_MS,
        distanceInterval: LOCATION_DISTANCE_INTERVAL_M,
        pausesUpdatesAutomatically: false,
        showsBackgroundLocationIndicator: true,
        foregroundService: {
          notificationTitle: t("crew.loc.notifTitle"),
          notificationBody: t("crew.loc.notifBody"),
          notificationColor: "#0f2f57",
        },
      });
    }
    return "background";
  });
}

async function stopBackgroundUpdatesOnly(): Promise<void> {
  try {
    const running = await Location.hasStartedLocationUpdatesAsync(CREW_TRIP_LOCATION_TASK);
    if (running) {
      await Location.stopLocationUpdatesAsync(CREW_TRIP_LOCATION_TASK);
    }
  } catch {
    // Task not registered or location services unavailable: already stopped.
  }
}

async function stopCrewTripLocationUnsafe(): Promise<void> {
  try {
    await SecureStore.deleteItemAsync(ACTIVE_TRIP_KEY);
  } catch {
    // ignore missing key
  }
  try {
    await SecureStore.deleteItemAsync(PENDING_FIXES_KEY);
  } catch {
    // ignore missing key
  }
  await stopBackgroundUpdatesOnly();
}

/** Clears the active trip id and pending fixes and stops background location updates immediately (serialised). */
export function stopCrewTripLocation(): Promise<void> {
  return serializeLifecycle(stopCrewTripLocationUnsafe);
}

/** Two-step Android 11+ / iOS permission request after the crew member accepts the Prominent Disclosure. */
export async function requestCrewLocationPermissions(): Promise<
  "background" | "foreground" | "denied"
> {
  let fg = await Location.getForegroundPermissionsAsync();
  if (!fg.granted) {
    fg = await Location.requestForegroundPermissionsAsync();
  }
  if (!fg.granted) return "denied";

  let bg = await Location.getBackgroundPermissionsAsync();
  if (!bg.granted) {
    bg = await Location.requestBackgroundPermissionsAsync();
  }
  return bg.granted ? "background" : "foreground";
}

// Register the headless OS task once at module load (imported by app/_layout.tsx).
// Never requests permissions or starts tracking on import; only executes when OS delivers a started crew task.
if (typeof TaskManager.defineTask === "function") {
  TaskManager.defineTask<{ locations?: Location.LocationObject[] }>(
    CREW_TRIP_LOCATION_TASK,
    async ({ data, error }) => {
      if (error || !data?.locations?.length) return;
      await handleCrewLocationUpdate(data.locations);
    },
  );
}
