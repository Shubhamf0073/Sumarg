import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { SignedOut } from "./auth";
import { api } from "./client";
import type { components } from "./schema";

export type Trip = components["schemas"]["Trip"];
export type TripAdd = components["schemas"]["TripAdd"];
export type TripScans = components["schemas"]["TripScans"];
export type TripNotBoardedItem = components["schemas"]["TripNotBoardedItem"];
export type ScanList = components["schemas"]["ScanList"];

const TRIPS = ["school", "trips"] as const;

function fail(status: number, message: string | undefined, fallback: string): never {
  if (status === 401) throw new SignedOut();
  throw new Error(message ?? fallback);
}

/** Trips page: one day's trips (IST date; pages of 200 followed to the end — a school has tens a day). */
export function useTrips(date: string) {
  return useQuery({
    queryKey: [...TRIPS, date],
    queryFn: async () => {
      const all: Trip[] = [];
      let after = 0;
      for (;;) {
        const { data, error, response } = await api.GET("/api/school/trips", {
          params: { query: { date, after, limit: 200 } },
        });
        if (error || !data) fail(response.status, error?.message, "Could not load trips.");
        all.push(...(data.items ?? []));
        if (data.next == null) return all;
        after = data.next;
      }
    },
  });
}

/**
 * Trip detail: a Rev R trip's cabin scans (M8R.13, docs/05 §3) — a to-school trip's "arrived with" list, a
 * from-school trip's departure scans — and the route's students. Loaded when the detail opens; no polling.
 */
export function useTripScans(id: number, enabled: boolean) {
  return useQuery({
    queryKey: [...TRIPS, id, "scans"],
    enabled,
    queryFn: async () => {
      const { data, error, response } = await api.GET("/api/school/trips/{id}/scans", {
        params: { path: { id } },
      });
      if (error || !data) fail(response.status, error?.message, "Could not load the cabin scans.");
      return data;
    },
  });
}

/** Add a trip by hand; a cancelled trip of that route and day comes back (`restored`). */
export function useAddTrip() {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: async (body: TripAdd) => {
      const { data, error, response } = await api.POST("/api/school/trips", { body });
      if (error || !data) fail(response.status, error?.message, "Could not add the trip.");
      return data;
    },
    onSettled: () => qc.invalidateQueries({ queryKey: TRIPS }),
  });
}

export function useCancelTrip() {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: async ({
      id,
      version,
      reason,
      replaced,
    }: {
      id: number;
      version: number;
      reason: string;
      replaced: boolean;
    }) => {
      const { data, error, response } = await api.POST("/api/school/trips/{id}/cancel", {
        params: { path: { id } },
        body: { version, reason, replaced },
      });
      if (error || !data) fail(response.status, error?.message, "Could not cancel the trip.");
      return data;
    },
    onSettled: () => qc.invalidateQueries({ queryKey: TRIPS }),
  });
}

/** 409 trip_running: the bus still runs another trip; the message names it. Confirming sends end_running. */
export class TripRunning extends Error {}

/** The school starts today's trip now (M8R.16); `endRunning` after the user confirmed ending the bus's other trip. */
export function useStartTrip() {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: async ({
      id,
      version,
      endRunning,
    }: {
      id: number;
      version: number;
      endRunning: boolean;
    }) => {
      const { data, error, response } = await api.POST("/api/school/trips/{id}/start", {
        params: { path: { id } },
        body: { version, end_running: endRunning },
      });
      if (error?.code === "trip_running") throw new TripRunning(error.message);
      if (error || !data) fail(response.status, error?.message, "Could not start the trip.");
      return data;
    },
    onSettled: () => qc.invalidateQueries({ queryKey: TRIPS }),
  });
}

/** The school ends a running trip now (M8R.16). */
export function useEndTrip() {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: async ({ id, version }: { id: number; version: number }) => {
      const { data, error, response } = await api.POST("/api/school/trips/{id}/end", {
        params: { path: { id } },
        body: { version },
      });
      if (error || !data) fail(response.status, error?.message, "Could not end the trip.");
      return data;
    },
    onSettled: () => qc.invalidateQueries({ queryKey: TRIPS }),
  });
}
