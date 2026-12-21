import { useInfiniteQuery, useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { SignedOut } from "./auth";
import { api } from "./client";
import type { components } from "./schema";

/** M6.1 portal inbox: dashboard, alerts, incidents, absences, parent requests, announcements (docs/04). */
export type Dashboard = components["schemas"]["Dashboard"];
export type InboxAlert = components["schemas"]["InboxAlert"];
export type Incident = components["schemas"]["Incident"];
export type Absence = components["schemas"]["Absence"];
export type SchoolRequest = components["schemas"]["SchoolRequest"];
export type Announcement = components["schemas"]["Announcement"];
export type NewAnnouncement = components["schemas"]["NewAnnouncement"];

export type AlertStatus = "active" | "open" | "acknowledged" | "resolved";
export type IncidentStatus = "active" | "open" | "in_progress" | "resolved";
export type RequestStatus = "open" | "handled" | "all";

const KEY = {
  dashboard: ["school", "dashboard"],
  alerts: ["school", "alerts", "inbox"],
  incidents: ["school", "incidents"],
  absences: ["school", "absences"],
  requests: ["school", "requests"],
  announcements: ["school", "announcements"],
} as const;

const PAGE = 50;

function fail(status: number, message: string | undefined, fallback: string): never {
  if (status === 401) throw new SignedOut();
  throw new Error(message ?? fallback);
}

/** Dashboard counts (no polling: frontend rules; the screen has a Refresh button). */
export function useDashboard() {
  return useQuery({
    queryKey: KEY.dashboard,
    queryFn: async () => {
      const { data, error, response } = await api.GET("/api/school/dashboard");
      if (error || !data) fail(response.status, error?.message, "Could not load the dashboard.");
      return data;
    },
  });
}

/** Alerts inbox, newest first; more pages on demand. Not polled (the siren covers SOS within 10 s). */
export function useAlerts(status: AlertStatus) {
  return useInfiniteQuery({
    queryKey: [...KEY.alerts, status],
    initialPageParam: 0,
    queryFn: async ({ pageParam }) => {
      const { data, error, response } = await api.GET("/api/school/alerts", {
        params: { query: { status, before: pageParam, limit: PAGE } },
      });
      if (error || !data) fail(response.status, error?.message, "Could not load alerts.");
      return data;
    },
    getNextPageParam: (last) => last.next ?? undefined,
  });
}

function useInboxMutation<V, R>(fn: (v: V) => Promise<R>, keys: ReadonlyArray<readonly string[]>) {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: fn,
    onSettled: () =>
      Promise.all([...keys, KEY.dashboard].map((k) => qc.invalidateQueries({ queryKey: [...k] }))),
  });
}

export function useResolveAlert() {
  return useInboxMutation(
    async ({ id, resolution }: { id: number; resolution: string }) => {
      const { data, error, response } = await api.POST("/api/school/alerts/{id}/resolve", {
        params: { path: { id } },
        body: { resolution },
      });
      if (error || !data) fail(response.status, error?.message, "Could not resolve the alert.");
      return data;
    },
    [KEY.alerts, ["school", "alerts", "sos"], ["school", "alerts", "open"]],
  );
}

/** Acknowledge from the inbox (the siren has its own hook in alerts.ts). */
export function useAckFromInbox() {
  return useInboxMutation(
    async (id: number) => {
      const { data, error, response } = await api.POST("/api/school/alerts/{id}/acknowledge", {
        params: { path: { id } },
      });
      if (error || !data) fail(response.status, error?.message, "Could not acknowledge the alert.");
      return data;
    },
    [KEY.alerts, ["school", "alerts", "sos"], ["school", "alerts", "open"]],
  );
}

/** Ask the bus's unit to clear its SOS (ingest sends SOS_CLEAR); it doesn't acknowledge. */
export function useClearUnitSOS() {
  return useInboxMutation(
    async (id: number) => {
      const { data, error, response } = await api.POST("/api/school/alerts/{id}/clear-unit", {
        params: { path: { id } },
      });
      if (error || !data) fail(response.status, error?.message, "Could not ask the unit to clear.");
      return data;
    },
    [KEY.alerts],
  );
}

export function useIncidents(status: IncidentStatus) {
  return useInfiniteQuery({
    queryKey: [...KEY.incidents, status],
    initialPageParam: 0,
    queryFn: async ({ pageParam }) => {
      const { data, error, response } = await api.GET("/api/school/incidents", {
        params: { query: { status, before: pageParam, limit: PAGE } },
      });
      if (error || !data) fail(response.status, error?.message, "Could not load incidents.");
      return data;
    },
    getNextPageParam: (last) => last.next ?? undefined,
  });
}

export function useSetIncidentStatus() {
  return useInboxMutation(
    async ({
      id,
      ...body
    }: {
      id: number;
      from_status: Incident["status"];
      status: "in_progress" | "resolved";
      resolution?: string;
    }) => {
      const { data, error, response } = await api.PATCH("/api/school/incidents/{id}", {
        params: { path: { id } },
        body,
      });
      if (error || !data) fail(response.status, error?.message, "Could not update the incident.");
      return data;
    },
    [KEY.incidents],
  );
}

/** Absences on from … to (IST dates); every page followed (a school has at most hundreds in a month). */
export function useAbsences(from: string, to: string) {
  return useQuery({
    queryKey: [...KEY.absences, from, to],
    queryFn: async () => {
      const all: Absence[] = [];
      let after: string | undefined;
      for (;;) {
        const { data, error, response } = await api.GET("/api/school/absences", {
          params: { query: { from, to, after, limit: 200 } },
        });
        if (error || !data) fail(response.status, error?.message, "Could not load absences.");
        all.push(...(data.items ?? []));
        if (data.next == null) return all;
        after = data.next;
      }
    },
  });
}

export function useRequests(status: RequestStatus) {
  return useInfiniteQuery({
    queryKey: [...KEY.requests, status],
    initialPageParam: 0,
    queryFn: async ({ pageParam }) => {
      const { data, error, response } = await api.GET("/api/school/requests", {
        params: { query: { status, before: pageParam, limit: PAGE } },
      });
      if (error || !data) fail(response.status, error?.message, "Could not load requests.");
      return data;
    },
    getNextPageParam: (last) => last.next ?? undefined,
  });
}

export function useDecideRequest() {
  return useInboxMutation(
    async ({
      id,
      decision,
      response: text,
    }: {
      id: number;
      decision: "approve" | "reject";
      response: string;
    }) => {
      const path =
        decision === "approve"
          ? ("/api/school/requests/{id}/approve" as const)
          : ("/api/school/requests/{id}/reject" as const);
      const { data, error, response } = await api.POST(path, {
        params: { path: { id } },
        body: text ? { response: text } : {},
      });
      if (error || !data) fail(response.status, error?.message, "Could not save the decision.");
      return data;
    },
    [KEY.requests],
  );
}

export function useAnnouncements() {
  return useInfiniteQuery({
    queryKey: KEY.announcements,
    initialPageParam: 0,
    queryFn: async ({ pageParam }) => {
      const { data, error, response } = await api.GET("/api/school/announcements", {
        params: { query: { before: pageParam, limit: PAGE } },
      });
      if (error || !data) fail(response.status, error?.message, "Could not load announcements.");
      return data;
    },
    getNextPageParam: (last) => last.next ?? undefined,
  });
}

export function useCreateAnnouncement() {
  return useInboxMutation(
    async (body: NewAnnouncement) => {
      const { data, error, response } = await api.POST("/api/school/announcements", { body });
      if (error || !data) fail(response.status, error?.message, "Could not post the announcement.");
      return data;
    },
    [KEY.announcements],
  );
}
