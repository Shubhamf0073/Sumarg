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

export type Student = components["schemas"]["Student"];
export type StudentFields = components["schemas"]["StudentFields"];
export type StudentUpdate = components["schemas"]["StudentUpdate"];

/** List filters: q = name contains or admission no starts with; status "" = both. */
export type StudentFilter = { q: string; status: "" | "active" | "left" };

const STUDENTS = ["school", "students"] as const;
const PAGE = 100;

/** 409 conflict (duplicate admission number or student login mobile). */
export class StudentConflictError extends Error {
  constructor(
    message: string,
    public readonly field: "admission_no" | "mobile" | "other",
  ) {
    super(message);
  }
}

function fail(
  status: number,
  code: string | undefined,
  message: string | undefined,
  fallback: string,
): never {
  if (status === 401) throw new SignedOut();
  const msg = message ?? fallback;
  if (status === 409 && (code === "duplicate" || code === "student_mobile_taken")) {
    const lower = msg.toLowerCase();
    const field =
      code === "student_mobile_taken" || lower.includes("mobile")
        ? "mobile"
        : lower.includes("admission")
          ? "admission_no"
          : "other";
    throw new StudentConflictError(msg, field);
  }
  throw new Error(msg);
}

/** Students: pages of 100 by id ("Load more"); a school has hundreds, so not all at once. */
export function useStudents(f: StudentFilter) {
  return useInfiniteQuery({
    queryKey: [...STUDENTS, f],
    initialPageParam: 0,
    placeholderData: keepPreviousData,
    queryFn: async ({ pageParam }) => {
      const { data, error, response } = await api.GET("/api/school/students", {
        params: {
          query: {
            after: pageParam,
            limit: PAGE,
            ...(f.q.trim() ? { q: f.q.trim() } : {}),
            ...(f.status ? { status: f.status } : {}),
          },
        },
      });
      if (error || !data)
        fail(response.status, error?.code, error?.message, "Could not load students.");
      return { items: data.items ?? [], next: data.next ?? null };
    },
    getNextPageParam: (last) => last.next ?? undefined,
  });
}

export function useCreateStudent() {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: async (body: StudentFields) => {
      const { data, error, response } = await api.POST("/api/school/students", { body });
      if (error || !data)
        fail(response.status, error?.code, error?.message, "Could not add the student.");
      return data;
    },
    onSuccess: () => qc.invalidateQueries({ queryKey: STUDENTS }),
  });
}

export function useUpdateStudent(id: number) {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: async (body: StudentUpdate) => {
      const { data, error, response } = await api.PATCH("/api/school/students/{id}", {
        params: { path: { id } },
        body,
      });
      if (error || !data)
        fail(response.status, error?.code, error?.message, "Could not save the student.");
      return data;
    },
    // A 409 (changed meanwhile) also reloads, so the next try starts from the current version.
    onSettled: () => qc.invalidateQueries({ queryKey: STUDENTS }),
  });
}

export type Card = components["schemas"]["Card"];

/** One student with their current card (the list doesn't carry cards). */
export function useStudent(id: number) {
  return useQuery({
    queryKey: [...STUDENTS, "one", id],
    queryFn: async () => {
      const { data, error, response } = await api.GET("/api/school/students/{id}", {
        params: { path: { id } },
      });
      if (error || !data)
        fail(response.status, error?.code, error?.message, "Could not load the student.");
      return data;
    },
  });
}

/** Issues a card (uid as the desk reader typed it, or typed by hand); replaces the student's current one. */
export function useIssueCard(id: number) {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: async (uid: string) => {
      const { data, error, response } = await api.POST("/api/school/students/{id}/card", {
        params: { path: { id } },
        body: { uid },
      });
      if (error || !data)
        fail(response.status, error?.code, error?.message, "Could not issue the card.");
      return data;
    },
    onSettled: () => qc.invalidateQueries({ queryKey: [...STUDENTS, "one", id] }),
  });
}

export function useRevokeCard(id: number) {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: async (reason: string) => {
      const { error, response } = await api.DELETE("/api/school/students/{id}/card", {
        params: { path: { id } },
        body: { reason },
      });
      if (error) fail(response.status, error.code, error.message, "Could not revoke the card.");
    },
    onSettled: () => qc.invalidateQueries({ queryKey: [...STUDENTS, "one", id] }),
  });
}
