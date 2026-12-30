import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { SignedOut } from "./auth";
import { api } from "./client";
import type { components } from "./schema";

export type Settings = components["schemas"]["Settings"];
export type SettingsUpdate = components["schemas"]["SettingsUpdate"];

const SETTINGS = ["school", "settings"] as const;

/** 409 settings_changed: another administrator updated settings since this page loaded. */
export class SettingsConflictError extends Error {
  constructor(message: string) {
    super(message);
    this.name = "SettingsConflictError";
  }
}

function fail(
  status: number,
  code: string | undefined,
  message: string | undefined,
  fallback: string,
): never {
  if (status === 401) throw new SignedOut();
  if (status === 409 && code === "settings_changed") {
    throw new SettingsConflictError(
      message ??
        "Settings were updated by another admin. Reload latest settings to review and save again.",
    );
  }
  if (status === 423) {
    throw new Error(message ?? "This school is currently read-only. Changes are disabled.");
  }
  if (status === 403) {
    throw new Error(message ?? "Only all-campus administrators can change school settings.");
  }
  throw new Error(message ?? fallback);
}

/** `/settings`: full school settings and Previa-managed feature flags (requires `settings`). */
export function useSettings(enabled = true) {
  return useQuery({
    queryKey: SETTINGS,
    enabled,
    queryFn: async () => {
      const { data, error, response } = await api.GET("/api/school/settings");
      if (error || !data) {
        fail(response.status, error?.code, error?.message, "Could not load school settings.");
      }
      return data;
    },
  });
}

/** Update school settings with optimistic locking via `version` (409 `settings_changed` on conflict). */
export function useUpdateSettings() {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: async (body: SettingsUpdate) => {
      const { data, error, response } = await api.PATCH("/api/school/settings", { body });
      if (error || !data) {
        fail(response.status, error?.code, error?.message, "Could not save settings.");
      }
      return data;
    },
    onSuccess: (data) => {
      qc.setQueryData(SETTINGS, data);
    },
  });
}
