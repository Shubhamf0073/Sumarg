import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { SignedOut } from "./auth";
import { api } from "./client";
import type { components } from "./schema";

export type Campus = components["schemas"]["Campus"];
export type CampusFields = components["schemas"]["CampusFields"];
export type CampusUpdate = components["schemas"]["CampusUpdate"];

const CAMPUSES = ["school", "campuses"] as const;

function fail(status: number, message: string | undefined, fallback: string): never {
  if (status === 401) throw new SignedOut();
  throw new Error(message ?? fallback);
}

/** Settings → Campuses: every campus the user may see (pages of 200 followed to the end; schools have few). */
export function useCampuses() {
  return useQuery({
    queryKey: CAMPUSES,
    queryFn: async () => {
      const all: Campus[] = [];
      let after = 0;
      for (;;) {
        const { data, error, response } = await api.GET("/api/school/campuses", {
          params: { query: { after, limit: 200 } },
        });
        if (error || !data) fail(response.status, error?.message, "Could not load campuses.");
        all.push(...(data.items ?? []));
        if (data.next == null) return all;
        after = data.next;
      }
    },
  });
}

export function useCreateCampus() {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: async (body: CampusFields) => {
      const { data, error, response } = await api.POST("/api/school/campuses", { body });
      if (error || !data) fail(response.status, error?.message, "Could not add the campus.");
      return data;
    },
    onSuccess: () => qc.invalidateQueries({ queryKey: CAMPUSES }),
  });
}

export function useUpdateCampus(id: number) {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: async (body: CampusUpdate) => {
      const { data, error, response } = await api.PATCH("/api/school/campuses/{id}", {
        params: { path: { id } },
        body,
      });
      if (error || !data) fail(response.status, error?.message, "Could not save the campus.");
      return data;
    },
    // A 409 (changed meanwhile) also reloads, so the next try starts from the current version.
    onSettled: () => qc.invalidateQueries({ queryKey: CAMPUSES }),
  });
}
