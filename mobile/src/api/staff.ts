import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { api } from "./client";
import { ApiError } from "./parent";
import type { components } from "./schema";

export type InboxAlert = components["schemas"]["InboxAlert"];
/** The inbox's two views: open and acknowledged alerts, or the resolved ones. */
export type AlertView = "active" | "resolved";

/** The inbox refreshes this often while its screen is in front; pushes announce new alerts in between. */
export const ALERTS_POLL_MS = 30_000;

export const staffKeys = {
  alerts: (view: AlertView) => ["staff", "alerts", view] as const,
};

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

/** The alerts inbox of my scope (my campus, or every campus), newest first: the latest 50 of the view. */
export function useAlerts(view: AlertView, poll: boolean) {
  return useQuery({
    queryKey: staffKeys.alerts(view),
    queryFn: async () => {
      const r = await call(
        api.GET("/api/school/alerts", { params: { query: { status: view, limit: 50 } } }),
      );
      return r.items;
    },
    refetchInterval: poll ? ALERTS_POLL_MS : false,
  });
}

/** An alert as the active list shows it after acknowledging (the server's answer carries the new status). */
export function withAck(
  list: InboxAlert[] | undefined,
  id: number,
  ack: { status: InboxAlert["status"]; acknowledged_at: string | null },
): InboxAlert[] | undefined {
  return list?.map((a) =>
    a.id === id ? { ...a, status: ack.status, acknowledged_at: ack.acknowledged_at } : a,
  );
}

/** The active list once an alert is resolved: it leaves the list. */
export function withoutAlert(list: InboxAlert[] | undefined, id: number): InboxAlert[] | undefined {
  return list?.filter((a) => a.id !== id);
}

export function useAcknowledge() {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: (id: number) =>
      call(api.POST("/api/school/alerts/{id}/acknowledge", { params: { path: { id } } })),
    onSuccess: (ack, id) => {
      qc.setQueryData<InboxAlert[]>(staffKeys.alerts("active"), (l) => withAck(l, id, ack));
    },
  });
}

export function useResolve() {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: ({ id, resolution }: { id: number; resolution: string }) =>
      call(
        api.POST("/api/school/alerts/{id}/resolve", {
          params: { path: { id } },
          body: { resolution },
        }),
      ),
    onSuccess: (resolved) => {
      qc.setQueryData<InboxAlert[]>(staffKeys.alerts("active"), (l) =>
        withoutAlert(l, resolved.id),
      );
      qc.setQueryData<InboxAlert[]>(staffKeys.alerts("resolved"), (l) =>
        l ? [resolved, ...(withoutAlert(l, resolved.id) ?? [])] : l,
      );
    },
  });
}
