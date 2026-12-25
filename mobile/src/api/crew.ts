import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { stopCrewTripLocation } from "../driver/tripLocation";
import { installId } from "../session/install";
import { currentToken } from "../session/store";
import { api, BASE_URL } from "./client";
import { ApiError } from "./parent";
import type { components } from "./schema";

type S = components["schemas"];
export type Today = S["CrewToday"];
export type CrewTrip = S["CrewTrip"];
export type CrewStop = S["CrewStop"];
export type CrewStudent = S["CrewStudent"];
export type Inspection = S["Inspection"];
export type TripState = S["TripState"];
export type MarkRequest = S["MarkRequest"];
export type MarkResult = S["MarkResult"];
export type CrewIncident = S["CrewIncident"];
export type SOSRequest = S["Request"];

async function call<T>(p: Promise<{ data?: T; error?: unknown; response: Response }>): Promise<T> {
  let r: Awaited<typeof p>;
  try {
    r = await p;
  } catch {
    throw new ApiError(0);
  }
  if (!r.response.ok) {
    throw new ApiError(r.response.status, (r.error as { code?: string } | undefined)?.code);
  }
  return r.data as T;
}

export const crewKeys = { today: ["crew", "today"] as const };

/** Today: my trips with stops and students (one call). Pull to refresh; marks and trip actions patch it in place. */
export function useToday() {
  return useQuery({
    queryKey: crewKeys.today,
    queryFn: () => call(api.GET("/api/crew/today")),
  });
}

/** Patches one trip of the cached today list. */
function patchTrip(
  qc: ReturnType<typeof useQueryClient>,
  id: number,
  f: (t: CrewTrip) => CrewTrip,
) {
  qc.setQueryData<Today>(crewKeys.today, (d) =>
    d ? { ...d, trips: (d.trips ?? []).map((t) => (t.id === id ? f(t) : t)) } : d,
  );
}

function applyState(t: CrewTrip, s: TripState): CrewTrip {
  return {
    ...t,
    status: s.status,
    started_at: s.started_at,
    ended_at: s.ended_at,
    inspection_ok: s.inspection_ok,
    inspection_overridden: s.inspection_overridden,
  };
}

export function useInspection(tripId: number) {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: (body: Inspection) =>
      call(api.POST("/api/crew/trips/{id}/inspection", { params: { path: { id: tripId } }, body })),
    onSuccess: (s) => patchTrip(qc, tripId, (t) => applyState(t, s)),
  });
}

/** Start; `endRunning` after the driver confirmed ending the bus's other running trip (409 trip_running). */
export function useStartTrip(tripId: number) {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: (endRunning: boolean) =>
      call(
        api.POST("/api/crew/trips/{id}/start", {
          params: { path: { id: tripId } },
          body: endRunning ? { end_running: true } : undefined,
        }),
      ),
    onSuccess: (s, endRunning) => {
      patchTrip(qc, tripId, (t) => applyState(t, s));
      // The other trip on the bus ended too: read the list again once.
      if (endRunning) void qc.invalidateQueries({ queryKey: crewKeys.today, exact: true });
    },
  });
}

export function useEndTrip(tripId: number) {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: () =>
      call(api.POST("/api/crew/trips/{id}/end", { params: { path: { id: tripId } } })),
    onSuccess: (s) => {
      patchTrip(qc, tripId, (t) => applyState(t, s));
      void stopCrewTripLocation();
    },
  });
}

/** Puts a mark's boarding on the student's row of the trip (every stop and the off-stop list). */
export function withMark(t: CrewTrip, studentId: number, r: MarkResult): CrewTrip {
  const b = r.boarding;
  if (!b) return t;
  const last = { kind: b.kind, at: b.at, method: b.method };
  const fix = (s: CrewStudent) => (s.id === studentId ? { ...s, last } : s);
  return {
    ...t,
    stops: (t.stops ?? []).map((st) => ({ ...st, students: (st.students ?? []).map(fix) })),
    off_stop: (t.off_stop ?? []).map(fix),
  };
}

/** A manual mark (by hand or QR) with its Idempotency-Key: the caller keeps the key for a retry of the same mark. */
export function useMark(tripId: number) {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: ({ key, body }: { key: string; body: MarkRequest; studentId?: number }) =>
      call(
        api.POST("/api/crew/trips/{id}/boardings", {
          params: { path: { id: tripId }, header: { "Idempotency-Key": key } },
          body,
        }),
      ),
    onSuccess: (r, { studentId }) => {
      if (studentId) patchTrip(qc, tripId, (t) => withMark(t, studentId, r));
      // A QR mark names the student only on the server: read the list again once.
      else void qc.invalidateQueries({ queryKey: crewKeys.today, exact: true });
    },
  });
}

export function useSOS() {
  return useMutation({
    mutationFn: ({ key, body }: { key: string; body: SOSRequest }) =>
      call(api.POST("/api/crew/sos", { params: { header: { "Idempotency-Key": key } }, body })),
  });
}

export type IncidentDraft = {
  kind: string;
  description: string;
  tripId?: number;
  photos: string[]; // file URIs of JPEGs taken small (≤ 64 KB each)
};

/**
 * Incident report as multipart/form-data. openapi-fetch serialises JSON only, so this one goes through fetch with the
 * same bearer + install headers as every other call.
 */
export async function postIncident(key: string, d: IncidentDraft): Promise<CrewIncident> {
  const fd = new FormData();
  fd.append("kind", d.kind);
  fd.append("description", d.description);
  if (d.tripId) fd.append("trip_id", String(d.tripId));
  d.photos.forEach((uri, i) => {
    // React Native's FormData takes a file as {uri, name, type}.
    fd.append("photos", { uri, name: `photo-${i}.jpg`, type: "image/jpeg" } as unknown as Blob);
  });
  let res: Response;
  try {
    res = await fetch(`${BASE_URL}/api/crew/incidents`, {
      method: "POST",
      headers: {
        Authorization: `Bearer ${currentToken() ?? ""}`,
        "X-Install-Id": await installId(),
        "Idempotency-Key": key,
      },
      body: fd,
    });
  } catch {
    throw new ApiError(0);
  }
  const body = (await res.json().catch(() => null)) as (CrewIncident & { code?: string }) | null;
  if (!res.ok) throw new ApiError(res.status, body?.code);
  return body as CrewIncident;
}

export function useReportIncident() {
  return useMutation({
    mutationFn: ({ key, draft }: { key: string; draft: IncidentDraft }) => postIncident(key, draft),
  });
}
