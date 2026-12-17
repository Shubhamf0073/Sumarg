import { useInfiniteQuery, useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { SignedOut } from "./auth";
import { api } from "./client";
import type { components } from "./schema";

/** M6.3 /admin → Units (docs/04 "Admin", docs/05 §13). */
export type Unit = components["schemas"]["Unit"];
export type UnitDetail = components["schemas"]["UnitDetail"];
export type UnitStatus = Unit["status"];
export type CommandType = components["schemas"]["CommandIn"]["type"];
export type Provision = components["schemas"]["Provision"];

const UNITS = ["admin", "units"] as const;

function fail(status: number, message: string | undefined, fallback: string): never {
  if (status === 401) throw new SignedOut();
  throw new Error(message ?? fallback);
}

export type UnitFilter = { status: "" | UnitStatus; q: string };

export function useUnits(f: UnitFilter) {
  return useInfiniteQuery({
    queryKey: [...UNITS, "list", f],
    initialPageParam: 0,
    queryFn: async ({ pageParam }) => {
      const { data, error, response } = await api.GET("/api/admin/units", {
        params: {
          query: {
            before: pageParam,
            ...(f.status ? { status: f.status } : {}),
            ...(f.q ? { q: f.q } : {}),
          },
        },
      });
      if (error || !data) fail(response.status, error?.message, "Could not load units.");
      return data;
    },
    getNextPageParam: (last) => last.next ?? undefined,
  });
}

export function useUnit(id: number) {
  return useQuery({
    queryKey: [...UNITS, id],
    queryFn: async () => {
      const { data, error, response } = await api.GET("/api/admin/units/{id}", {
        params: { path: { id } },
      });
      if (error || !data) fail(response.status, error?.message, "Could not load the unit.");
      return data;
    },
  });
}

/** A unit write; refreshes the list and the unit pages. */
function useUnitWrite<V>(fn: (v: V) => Promise<unknown>) {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: fn,
    onSuccess: () => qc.invalidateQueries({ queryKey: UNITS }),
  });
}

export function useProvisionUnit() {
  return useUnitWrite(async (body: Provision) => {
    const { data, error, response } = await api.POST("/api/admin/units", { body });
    if (error || !data) fail(response.status, error?.message, "Could not register the unit.");
    return data;
  });
}

export function useAllocateUnit(id: number) {
  return useUnitWrite(async (school_id: number) => {
    const { data, error, response } = await api.POST("/api/admin/units/{id}/allocate", {
      params: { path: { id } },
      body: { school_id },
    });
    if (error || !data) fail(response.status, error?.message, "Could not allocate the unit.");
    return data;
  });
}

export function useInstallUnit(id: number) {
  return useUnitWrite(async (vehicle_id: number) => {
    const { data, error, response } = await api.POST("/api/admin/units/{id}/install", {
      params: { path: { id } },
      body: { vehicle_id },
    });
    if (error || !data) fail(response.status, error?.message, "Could not install the unit.");
    return data;
  });
}

export function useReplaceUnit(id: number) {
  return useUnitWrite(async (new_unit_id: number) => {
    const { data, error, response } = await api.POST("/api/admin/units/{id}/replace", {
      params: { path: { id } },
      body: { new_unit_id },
    });
    if (error || !data) fail(response.status, error?.message, "Could not replace the unit.");
    return data;
  });
}

export function useReturnUnit(id: number) {
  return useUnitWrite(async (secret: string) => {
    const { data, error, response } = await api.POST("/api/admin/units/{id}/return", {
      params: { path: { id } },
      body: { secret },
    });
    if (error || !data)
      fail(response.status, error?.message, "Could not return the unit to stock.");
    return data;
  });
}

export function useRetireUnit(id: number) {
  return useUnitWrite(async (reason: string) => {
    const { data, error, response } = await api.POST("/api/admin/units/{id}/retire", {
      params: { path: { id } },
      body: { reason },
    });
    if (error || !data) fail(response.status, error?.message, "Could not retire the unit.");
    return data;
  });
}

export function useSendCommand(id: number) {
  return useUnitWrite(async (body: { type: CommandType; confirm?: boolean }) => {
    const { data, error, response } = await api.POST("/api/admin/units/{id}/commands", {
      params: { path: { id } },
      body,
    });
    if (error || !data) fail(response.status, error?.message, "Could not send the command.");
    return data;
  });
}
