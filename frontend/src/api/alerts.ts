import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { SignedOut } from "./auth";
import { api } from "./client";
import type { components } from "./schema";

export type OpenSos = components["schemas"]["SOS"];

const SOS = ["school", "alerts", "sos"] as const;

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
    onSettled: () => qc.invalidateQueries({ queryKey: SOS }),
  });
}
