import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { SignedOut } from "./auth";
import { api } from "./client";
import type { components } from "./schema";

export type Settings = components["schemas"]["Settings"];
export type SettingsUpdate = components["schemas"]["SettingsUpdate"];

const SETTINGS = ["school", "settings"] as const;

function fail(status: number, message: string | undefined, fallback: string): never {
  if (status === 401) throw new SignedOut();
  throw new Error(message ?? fallback);
}

/** `/settings`: student app access toggles and Previa-managed feature flags (requires `settings`). */
export function useSettings(enabled = true) {
  return useQuery({
    queryKey: SETTINGS,
    enabled,
    queryFn: async () => {
      const { data, error, response } = await api.GET("/api/school/settings");
      if (error || !data) fail(response.status, error?.message, "Could not load school settings.");
      return data;
    },
  });
}

/** Update student-role toggles; turning `student_login_enabled` off revokes active student sessions immediately. */
export function useUpdateSettings() {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: async (body: SettingsUpdate) => {
      const { data, error, response } = await api.PATCH("/api/school/settings", { body });
      if (error || !data) fail(response.status, error?.message, "Could not save settings.");
      return data;
    },
    onSuccess: (data) => {
      qc.setQueryData(SETTINGS, data);
    },
  });
}
