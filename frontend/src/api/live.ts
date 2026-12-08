import { useQuery } from "@tanstack/react-query";
import { SignedOut } from "./auth";
import { api } from "./client";
import type { components } from "./schema";

export type BoardBus = components["schemas"]["BoardBus"];
/** Position is null when the bus has no fix yet (the generated type doesn't say so). */
export type Position = components["schemas"]["Position"] | null;

/**
 * Live board: every bus in scope with its running trip and latest position, polled every 10 s
 * while the page is open and visible (docs/04 "Live").
 */
export function useLiveBoard() {
  return useQuery({
    queryKey: ["school", "live"],
    queryFn: async () => {
      const { data, error, response } = await api.GET("/api/school/live");
      if (error || !data) {
        if (response.status === 401) throw new SignedOut();
        throw new Error(error?.message ?? "Could not load the live board.");
      }
      return data;
    },
    refetchInterval: 10_000,
    refetchIntervalInBackground: false,
  });
}
