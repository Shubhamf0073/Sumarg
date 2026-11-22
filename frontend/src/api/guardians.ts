import {
  keepPreviousData,
  useInfiniteQuery,
  useMutation,
  useQuery,
  useQueryClient,
} from "@tanstack/react-query";
import { SignedOut } from "./auth";
import { api } from "./client";
import type { components } from "./schema";

export type Guardian = components["schemas"]["Guardian"];
export type GuardianListItem = components["schemas"]["GuardianListItem"];
export type GuardianUpdate = components["schemas"]["GuardianUpdate"];
export type Invite = components["schemas"]["Invite"];
export type StudentGuardian = components["schemas"]["StudentGuardian"];
export type StudentGuardianIn = components["schemas"]["StudentGuardianIn"];

const GUARDIANS = ["school", "guardians"] as const;
const PAGE = 100;

function fail(status: number, message: string | undefined, fallback: string): never {
  if (status === 401) throw new SignedOut();
  throw new Error(message ?? fallback);
}

/** Guardians: pages of 100 by id ("Load more"); q = name contains or mobile starts with. */
export function useGuardians(q: string) {
  return useInfiniteQuery({
    queryKey: [...GUARDIANS, "list", q],
    initialPageParam: 0,
    placeholderData: keepPreviousData,
    queryFn: async ({ pageParam }) => {
      const { data, error, response } = await api.GET("/api/school/guardians", {
        params: { query: { after: pageParam, limit: PAGE, ...(q.trim() ? { q: q.trim() } : {}) } },
      });
      if (error || !data) fail(response.status, error?.message, "Could not load guardians.");
      return { items: data.items ?? [], next: data.next ?? null };
    },
    getNextPageParam: (last) => last.next ?? undefined,
  });
}

export function useUpdateGuardian(id: number) {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: async (body: GuardianUpdate) => {
      const { data, error, response } = await api.PATCH("/api/school/guardians/{id}", {
        params: { path: { id } },
        body,
      });
      if (error || !data) fail(response.status, error?.message, "Could not save the guardian.");
      return data;
    },
    // A 409 (changed meanwhile) also reloads, so the next try starts from the current version.
    onSettled: () => qc.invalidateQueries({ queryKey: GUARDIANS }),
  });
}

/** Sends the guardian the invite SMS (at most one per IST day: `queued` false then) and returns the school's
 * invite page, `/i/<school code>` — the same link and QR for every guardian. */
export function useInviteGuardian() {
  return useMutation({
    mutationFn: async (id: number) => {
      const { data, error, response } = await api.POST("/api/school/guardians/{id}/invite", {
        params: { path: { id } },
      });
      if (error || !data) fail(response.status, error?.message, "Could not send the invite.");
      return data;
    },
  });
}

/** A student's guardians and pickup permissions, primary first. */
export function useStudentGuardians(studentId: number) {
  return useQuery({
    queryKey: [...GUARDIANS, "student", studentId],
    queryFn: async () => {
      const { data, error, response } = await api.GET("/api/school/students/{id}/guardians", {
        params: { path: { id: studentId } },
      });
      if (error || !data) fail(response.status, error?.message, "Could not load the guardians.");
      return data.items ?? [];
    },
  });
}

/** 409 guardian_exists: a known mobile came with another name; the message names the stored guardian(s). */
export class GuardianExists extends Error {}

export function useSetStudentGuardians(studentId: number) {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: async (guardians: StudentGuardianIn[]) => {
      const { data, error, response } = await api.PUT("/api/school/students/{id}/guardians", {
        params: { path: { id: studentId } },
        body: { guardians },
      });
      if (error?.code === "guardian_exists") throw new GuardianExists(error.message);
      if (error || !data) fail(response.status, error?.message, "Could not save the guardians.");
      return data.items ?? [];
    },
    onSuccess: () => qc.invalidateQueries({ queryKey: GUARDIANS }),
  });
}
