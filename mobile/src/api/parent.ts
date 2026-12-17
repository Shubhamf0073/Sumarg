import {
  type InfiniteData,
  useInfiniteQuery,
  useMutation,
  useQuery,
  useQueryClient,
} from "@tanstack/react-query";
import { initLang, type Lang } from "../i18n";
import { installId } from "../session/install";
import { currentToken } from "../session/store";
import { api, BASE_URL } from "./client";
import type { components } from "./schema";

type S = components["schemas"];
export type Home = S["ParentHome"];
export type HomeChild = S["ParentHomeChild"];
export type TodayTrip = S["ParentTodayTrip"];
export type Child = S["ParentChild"];
export type Live = S["ParentLive"];
export type Trip = S["ParentTrip"];
export type Notification = S["ParentNotification"];
export type Request = S["ParentRequest"];
export type AbsenceFields = S["ParentAbsenceFields"];
export type RequestFields = S["ParentRequestFields"];
export type RouteStops = S["ParentRouteStops"];

/** A refused API call: the screen shows `errorKey(code)`; status 0 = no answer (offline). */
export class ApiError extends Error {
  constructor(
    readonly status: number,
    readonly code?: string,
  ) {
    super(code ?? `http_${status}`);
  }
}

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

export const keys = {
  home: ["parent", "home"] as const,
  child: (id: number) => ["parent", "child", id] as const,
  childStops: (id: number) => ["parent", "child", id, "stops"] as const,
  live: (routeId: number) => ["parent", "live", routeId] as const,
  trip: (id: number) => ["parent", "trip", id] as const,
  notifications: ["parent", "notifications"] as const,
  requests: ["parent", "requests"] as const,
};

/** Home: children with today's trips, unread announcements, my language (applied to the app on every load). */
export function useHome() {
  return useQuery({
    queryKey: keys.home,
    queryFn: async () => {
      const home = await call(api.GET("/api/parent/home"));
      initLang(home.language);
      return home;
    },
  });
}

export function useChild(id: number) {
  return useQuery({
    queryKey: keys.child(id),
    queryFn: () => call(api.GET("/api/parent/children/{id}", { params: { path: { id } } })),
    enabled: id > 0,
  });
}

/** Stops my child may ask to change to (the set the server accepts), for the stop-change picker. */
export function useChildStops(id: number | null, enabled: boolean) {
  return useQuery({
    queryKey: keys.childStops(id ?? 0),
    queryFn: () =>
      call(api.GET("/api/parent/children/{id}/stops", { params: { path: { id: id ?? 0 } } })),
    enabled: enabled && id !== null && id > 0,
    staleTime: 5 * 60_000,
  });
}

export function useTrip(id: number) {
  return useQuery({
    queryKey: keys.trip(id),
    queryFn: () => call(api.GET("/api/parent/trips/{id}", { params: { path: { id } } })),
    enabled: id > 0,
  });
}

/** Live bus: every 10 s only while `active` (screen focused, app in front); 409 `no_trip` is an answer, not a retry. */
export function useLive(routeId: number | null, active: boolean) {
  return useQuery({
    queryKey: keys.live(routeId ?? 0),
    queryFn: () =>
      call(
        api.GET("/api/parent/live/{route_id}", { params: { path: { route_id: routeId ?? 0 } } }),
      ),
    enabled: routeId !== null && active,
    refetchInterval: active ? 10_000 : false,
    staleTime: 0,
    retry: (n, e) => !(e instanceof ApiError && e.status >= 400 && e.status < 500) && n < 1,
  });
}

export function useNotifications() {
  return useInfiniteQuery({
    queryKey: keys.notifications,
    queryFn: ({ pageParam }) =>
      call(
        api.GET("/api/parent/notifications", {
          params: { query: { limit: 50, ...(pageParam ? { after: pageParam } : {}) } },
        }),
      ),
    initialPageParam: 0,
    getNextPageParam: (last) => last.next ?? undefined,
  });
}

export function useRequests() {
  return useQuery({
    queryKey: keys.requests,
    queryFn: () => call(api.GET("/api/parent/requests")),
  });
}

/** Mark absent. The child's card and today's trips change: both are read again once. */
export function useMarkAbsent() {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: (body: AbsenceFields) => call(api.POST("/api/parent/absences", { body })),
    onSuccess: (a) => {
      qc.setQueryData<Child>(keys.child(a.student_id), (c) =>
        c
          ? {
              ...c,
              absences: [...(c.absences ?? []), a].sort((x, y) =>
                x.on_date.localeCompare(y.on_date),
              ),
            }
          : c,
      );
      void qc.invalidateQueries({ queryKey: keys.home, exact: true });
    },
  });
}

export function useCancelAbsence(studentId: number) {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: async (id: number) => {
      await call(api.DELETE("/api/parent/absences/{id}", { params: { path: { id } } }));
      return id;
    },
    onSuccess: (id) => {
      qc.setQueryData<Child>(keys.child(studentId), (c) =>
        c ? { ...c, absences: (c.absences ?? []).filter((a) => a.id !== id) } : c,
      );
      void qc.invalidateQueries({ queryKey: keys.home, exact: true });
    },
  });
}

export function useSendRequest() {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: (body: RequestFields) => call(api.POST("/api/parent/requests", { body })),
    onSuccess: (r) => {
      qc.setQueryData<{ items: Request[] | null }>(keys.requests, (d) =>
        d ? { ...d, items: [r, ...(d.items ?? [])] } : d,
      );
    },
  });
}

/** Mark one announcement read: it leaves home at once (the same on every phone, server-side). */
export function useMarkRead() {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: async (id: number) => {
      await call(api.POST("/api/parent/announcements/{id}/read", { params: { path: { id } } }));
      return id;
    },
    onMutate: (id) => {
      qc.setQueryData<Home>(keys.home, (h) =>
        h ? { ...h, announcements: (h.announcements ?? []).filter((a) => a.id !== id) } : h,
      );
    },
    onError: () => void qc.invalidateQueries({ queryKey: keys.home, exact: true }),
  });
}

/** My app and push language. Applied to the app once the server took it. */
export function useSetLanguage() {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: async (language: Lang) => {
      await call(api.PATCH("/api/parent/settings", { body: { language } }));
      return language;
    },
    onSuccess: (language) => {
      qc.setQueryData<Home>(keys.home, (h) => (h ? { ...h, language } : h));
      initLang(language);
    },
  });
}

/** Image source for a boarding photo: the same bearer + install headers as every call (Nginx serves the JPEG). */
export async function photoSource(boardingId: number) {
  return {
    uri: `${BASE_URL}/api/parent/boardings/${boardingId}/photo`,
    headers: {
      Authorization: `Bearer ${currentToken() ?? ""}`,
      "X-Install-Id": await installId(),
    },
  };
}

export type NotificationPages = InfiniteData<{ items: Notification[] | null; next: number | null }>;
