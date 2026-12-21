import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { SignedOut } from "./auth";
import { api } from "./client";
import type { components } from "./schema";

export type OpenSos = components["schemas"]["SOS"];
export type OpenAlert = components["schemas"]["InboxAlert"];

const SOS = ["school", "alerts", "sos"] as const;
const OPEN = ["school", "alerts", "open"] as const;
/** The bell lists this many; more shows as "20+". */
export const BELL_LIMIT = 20;

function fail(status: number, message: string | undefined, fallback: string): never {
  if (status === 401) throw new SignedOut();
  throw new Error(message ?? fallback);
}

/**
 * Open SOS alerts of my scope, for the siren on every portal screen (docs/05 §7). Polled every
 * 10 s, in the background too: an SOS must ring even when the tab isn't in front.
 */
export function useOpenSos(enabled: boolean) {
  return useQuery({
    queryKey: SOS,
    enabled,
    queryFn: async () => {
      const { data, error, response } = await api.GET("/api/school/alerts/sos");
      if (error || !data) fail(response.status, error?.message, "Could not check for SOS alerts.");
      return data;
    },
    refetchInterval: 10_000,
    refetchIntervalInBackground: true,
  });
}

/**
 * The notification bell on every portal screen (M8R.28, docs/02 A36): open alerts of my scope — "unread" is open,
 * not yet acknowledged by anyone (human decision 2026-12-21) — high/critical first, then newest (M8R.28a: many
 * normal alerts can't push an urgent one off the list), at most BELL_LIMIT. Polled every 10 s like the siren, in the
 * background too, so a high/critical one chimes in a tab that isn't in front.
 */
export function useOpenAlerts(enabled: boolean) {
  return useQuery({
    queryKey: OPEN,
    enabled,
    queryFn: async () => {
      const { data, error, response } = await api.GET("/api/school/alerts", {
        params: { query: { status: "open", limit: BELL_LIMIT, urgent_first: true } },
      });
      if (error || !data) fail(response.status, error?.message, "Could not check for new alerts.");
      return { items: data.items ?? [], more: data.next != null };
    },
    refetchInterval: 10_000,
    refetchIntervalInBackground: true,
  });
}

/** Acknowledge an alert: an SOS stops ringing and repeating its pushes. */
export function useAcknowledgeAlert() {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: async (id: number) => {
      const { data, error, response } = await api.POST("/api/school/alerts/{id}/acknowledge", {
        params: { path: { id } },
      });
      if (error || !data) fail(response.status, error?.message, "Could not acknowledge the alert.");
      return data;
    },
    onSettled: () =>
      Promise.all([SOS, OPEN].map((k) => qc.invalidateQueries({ queryKey: [...k] }))),
  });
}
