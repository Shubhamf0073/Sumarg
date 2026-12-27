import {
  type InfiniteData,
  useInfiniteQuery,
  useMutation,
  useQuery,
  useQueryClient,
} from "@tanstack/react-query";
import { initLang } from "../i18n";
import { api } from "./client";
import { ApiError } from "./parent";
import type { components } from "./schema";

type S = components["schemas"];
export type StudentHome = S["StudentHome"];
export type StudentProfile = S["StudentProfile"];
export type StudentTodayTrip = S["StudentTodayTrip"];
export type StudentAbsence = S["StudentAbsence"];
export type StudentAbsenceFields = S["StudentAbsenceFields"];
export type StudentAnnouncement = S["StudentAnnouncement"];
export type StudentNotification = S["StudentNotification"];
export type StudentTrip = S["StudentTrip"];

async function call<T>(p: Promise<{ data?: T; error?: unknown; response: Response }>): Promise<T> {
  let r: Awaited<typeof p>;
  try {
    r = await p;
  } catch {
    throw new ApiError(0);
  }
  if (!r.response.ok) {
    throw new ApiError(r.response.status, (r.error as { code?: string } | undefined)?.code);
  }
  return r.data as T;
}

export const studentKeys = {
  home: ["student", "home"] as const,
  absences: ["student", "absences"] as const,
  notifications: ["student", "notifications"] as const,
  trip: (id: number) => ["student", "trip", id] as const,
  live: (routeId: number) => ["student", "live", routeId] as const,
};

/** Student home aggregate: 30 s polling only while the screen is focused and the app is active. */
export function useStudentHome(active = false) {
  return useQuery({
    queryKey: studentKeys.home,
    queryFn: async () => {
      const home = await call(api.GET("/api/student/home"));
      initLang(home.language);
      return home;
    },
    refetchInterval: active ? 30_000 : false,
  });
}

export function useStudentAbsences(enabled: boolean) {
  return useQuery({
    queryKey: studentKeys.absences,
    queryFn: () => call(api.GET("/api/student/absences")),
    enabled,
  });
}

export function useCreateStudentAbsence() {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: (body: StudentAbsenceFields) =>
      call(api.POST("/api/student/absences", { body })),
    onSuccess: (created) => {
      qc.setQueryData<{ items: StudentAbsence[] | null }>(studentKeys.absences, (prev) =>
        prev
          ? {
              ...prev,
              items: [...(prev.items ?? []), created].sort((a, b) =>
                a.on_date.localeCompare(b.on_date),
              ),
            }
          : { items: [created] },
      );
      void qc.invalidateQueries({ queryKey: studentKeys.home, exact: true });
    },
  });
}

export function useCancelStudentAbsence() {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: async (id: number) => {
      await call(api.DELETE("/api/student/absences/{id}", { params: { path: { id } } }));
      return id;
    },
    onSuccess: (id) => {
      qc.setQueryData<{ items: StudentAbsence[] | null }>(studentKeys.absences, (prev) =>
        prev ? { ...prev, items: (prev.items ?? []).filter((a) => a.id !== id) } : prev,
      );
      void qc.invalidateQueries({ queryKey: studentKeys.home, exact: true });
    },
  });
}

export function useMarkStudentAnnouncementRead() {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: async (id: number) => {
      await call(
        api.POST("/api/student/announcements/{id}/read", { params: { path: { id } } }),
      );
      return id;
    },
    onMutate: (id) => {
      qc.setQueryData<StudentHome>(studentKeys.home, (h) =>
        h ? { ...h, announcements: (h.announcements ?? []).filter((a) => a.id !== id) } : h,
      );
    },
    onError: () => void qc.invalidateQueries({ queryKey: studentKeys.home, exact: true }),
  });
}

export function useStudentNotifications() {
  return useInfiniteQuery({
    queryKey: studentKeys.notifications,
    queryFn: ({ pageParam }) =>
      call(
        api.GET("/api/student/notifications", {
          params: { query: { limit: 50, ...(pageParam ? { after: pageParam } : {}) } },
        }),
      ),
    initialPageParam: 0,
    getNextPageParam: (last) => last.next ?? undefined,
  });
}

export function useStudentTrip(id: number) {
  return useQuery({
    queryKey: studentKeys.trip(id),
    queryFn: () => call(api.GET("/api/student/trips/{id}", { params: { path: { id } } })),
    enabled: id > 0,
  });
}

export function useStudentLive(routeId: number | null, active: boolean) {
  return useQuery({
    queryKey: studentKeys.live(routeId ?? 0),
    queryFn: () =>
      call(
        api.GET("/api/student/live/{route_id}", { params: { path: { route_id: routeId ?? 0 } } }),
      ),
    enabled: routeId !== null && active,
    refetchInterval: active ? 10_000 : false,
    staleTime: 0,
    retry: (n, e) => !(e instanceof ApiError && e.status >= 400 && e.status < 500) && n < 1,
  });
}

export type StudentNotificationPages = InfiniteData<{
  items: StudentNotification[] | null;
  next: number | null;
}>;
