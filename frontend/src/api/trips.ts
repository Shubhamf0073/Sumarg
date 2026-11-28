import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { SignedOut } from "./auth";
import { api } from "./client";
import type { components } from "./schema";

export type Trip = components["schemas"]["Trip"];
export type TripAdd = components["schemas"]["TripAdd"];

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
