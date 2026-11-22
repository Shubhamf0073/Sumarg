import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { SignedOut } from "./auth";
import { api } from "./client";
import type { components } from "./schema";

export type Route = components["schemas"]["Route"];
export type RouteFields = components["schemas"]["RouteFields"];
export type RouteUpdate = components["schemas"]["RouteUpdate"];
export type Stop = components["schemas"]["Stop"];
export type StopIn = components["schemas"]["StopIn"];
export type StopsBody = components["schemas"]["StopsBody"];

const ROUTES = ["school", "routes"] as const;
const stopsKey = (id: number) => ["school", "routes", id, "stops"] as const;

function fail(status: number, message: string | undefined, fallback: string): never {
  if (status === 401) throw new SignedOut();
  throw new Error(message ?? fallback);
}

/** Routes list: every route the user may see (pages of 200 followed to the end; a school has tens). */
export function useRoutes() {
  return useQuery({
    queryKey: ROUTES,
    queryFn: async () => {
      const all: Route[] = [];
      let after = 0;
      for (;;) {
        const { data, error, response } = await api.GET("/api/school/routes", {
          params: { query: { after, limit: 200 } },
        });
        if (error || !data) fail(response.status, error?.message, "Could not load routes.");
        all.push(...(data.items ?? []));
        if (data.next == null) return all;
        after = data.next;
      }
    },
  });
}

export function useCreateRoute() {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: async (body: RouteFields) => {
      const { data, error, response } = await api.POST("/api/school/routes", { body });
      if (error || !data) fail(response.status, error?.message, "Could not add the route.");
      return data;
    },
    onSuccess: () => qc.invalidateQueries({ queryKey: ROUTES }),
  });
}

export function useUpdateRoute(id: number) {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: async (body: RouteUpdate) => {
      const { data, error, response } = await api.PATCH("/api/school/routes/{id}", {
        params: { path: { id } },
        body,
      });
      if (error || !data) fail(response.status, error?.message, "Could not save the route.");
      return data;
    },
    // A 409 (changed meanwhile) also reloads, so the next try starts from the current version.
    onSettled: () => qc.invalidateQueries({ queryKey: ROUTES }),
  });
}

/** The stops editor's view of one route (also the student form's stop picker; id 0 = none yet, not fetched). */
export function useRouteStops(id: number) {
  return useQuery({
    queryKey: stopsKey(id),
    enabled: id > 0,
    queryFn: async () => {
      const { data, error, response } = await api.GET("/api/school/routes/{id}/stops", {
        params: { path: { id } },
      });
      if (error || !data)
        fail(response.status, error?.message, "Could not load the route's stops.");
      return data;
    },
  });
}

/** Save the stops; the server calls Google Routes once if their positions changed. */
export function useSaveStops(id: number) {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: async (body: { version: number; stops: StopIn[] }) => {
      const { data, error, response } = await api.PUT("/api/school/routes/{id}/stops", {
        params: { path: { id } },
        body,
      });
      if (error || !data) fail(response.status, error?.message, "Could not save the stops.");
      return data;
    },
    onSuccess: (data) => qc.setQueryData(stopsKey(id), data),
    onSettled: () => {
      qc.invalidateQueries({ queryKey: ROUTES });
      qc.invalidateQueries({ queryKey: stopsKey(id) });
    },
  });
}
