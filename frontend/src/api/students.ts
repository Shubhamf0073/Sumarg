import {
  keepPreviousData,
  useInfiniteQuery,
  useMutation,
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

function fail(status: number, message: string | undefined, fallback: string): never {
  if (status === 401) throw new SignedOut();
  throw new Error(message ?? fallback);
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
      if (error || !data) fail(response.status, error?.message, "Could not load students.");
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
      if (error || !data) fail(response.status, error?.message, "Could not add the student.");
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
      if (error || !data) fail(response.status, error?.message, "Could not save the student.");
      return data;
    },
    // A 409 (changed meanwhile) also reloads, so the next try starts from the current version.
    onSettled: () => qc.invalidateQueries({ queryKey: STUDENTS }),
  });
}
