import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { SignedOut } from "./auth";
import { api } from "./client";
import type { components } from "./schema";

export type CrewMember = components["schemas"]["CrewMember"];
export type CrewRecord = components["schemas"]["CrewRecord"];
export type CrewRecordCreate = components["schemas"]["CrewRecordCreate"];
export type CrewRecordUpdate = components["schemas"]["CrewRecordUpdate"];
/** What the form edits (create adds user_id, update adds version). */
export type CrewRecordFields = Omit<CrewRecordUpdate, "version">;

const CREW = ["school", "crew"] as const;

function fail(status: number, message: string | undefined, fallback: string): never {
  if (status === 401) throw new SignedOut();
  throw new Error(message ?? fallback);
}

/** Fleet → Crew: every driver/attendant the user may see, with their record (pages of 200 followed to the end). */
export function useCrew() {
  return useQuery({
    queryKey: CREW,
    queryFn: async () => {
      const all: CrewMember[] = [];
      let after = 0;
      for (;;) {
        const { data, error, response } = await api.GET("/api/school/crew", {
          params: { query: { after, limit: 200 } },
        });
        if (error || !data) fail(response.status, error?.message, "Could not load crew.");
        all.push(...(data.items ?? []));
        if (data.next == null) return all;
        after = data.next;
      }
    },
  });
}

export function useCreateCrewRecord() {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: async (body: CrewRecordCreate) => {
      const { data, error, response } = await api.POST("/api/school/crew", { body });
      if (error || !data) fail(response.status, error?.message, "Could not add the crew record.");
      return data;
    },
    onSettled: () => qc.invalidateQueries({ queryKey: CREW }),
  });
}

export function useUpdateCrewRecord(id: number) {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: async (body: CrewRecordUpdate) => {
      const { data, error, response } = await api.PATCH("/api/school/crew/{id}", {
        params: { path: { id } },
        body,
      });
      if (error || !data) fail(response.status, error?.message, "Could not save the crew record.");
      return data;
    },
    // A 409 (changed meanwhile) also reloads, so the next try starts from the current version.
    onSettled: () => qc.invalidateQueries({ queryKey: CREW }),
  });
}
