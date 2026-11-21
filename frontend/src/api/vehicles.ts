import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { SignedOut } from "./auth";
import { api } from "./client";
import type { components } from "./schema";

export type Vehicle = components["schemas"]["Vehicle"];
export type VehicleFields = components["schemas"]["VehicleFields"];
export type VehicleUpdate = components["schemas"]["VehicleUpdate"];

const VEHICLES = ["school", "vehicles"] as const;

function fail(status: number, message: string | undefined, fallback: string): never {
  if (status === 401) throw new SignedOut();
  throw new Error(message ?? fallback);
}

/** Fleet → Vehicles: every vehicle the user may see (pages of 200 followed to the end; a school has tens). */
export function useVehicles() {
  return useQuery({
    queryKey: VEHICLES,
    queryFn: async () => {
      const all: Vehicle[] = [];
      let after = 0;
      for (;;) {
        const { data, error, response } = await api.GET("/api/school/vehicles", {
          params: { query: { after, limit: 200 } },
        });
        if (error || !data) fail(response.status, error?.message, "Could not load vehicles.");
        all.push(...(data.items ?? []));
        if (data.next == null) return all;
        after = data.next;
      }
    },
  });
}

export function useCreateVehicle() {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: async (body: VehicleFields) => {
      const { data, error, response } = await api.POST("/api/school/vehicles", { body });
      if (error || !data) fail(response.status, error?.message, "Could not add the vehicle.");
      return data;
    },
    onSuccess: () => qc.invalidateQueries({ queryKey: VEHICLES }),
  });
}

export function useUpdateVehicle(id: number) {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: async (body: VehicleUpdate) => {
      const { data, error, response } = await api.PATCH("/api/school/vehicles/{id}", {
        params: { path: { id } },
        body,
      });
      if (error || !data) fail(response.status, error?.message, "Could not save the vehicle.");
      return data;
    },
    // A 409 (changed meanwhile) also reloads, so the next try starts from the current version.
    onSettled: () => qc.invalidateQueries({ queryKey: VEHICLES }),
  });
}
