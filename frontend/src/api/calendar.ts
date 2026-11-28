import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { SignedOut } from "./auth";
import { api } from "./client";
import type { components } from "./schema";

export type Calendar = components["schemas"]["Calendar"];
export type Holiday = components["schemas"]["Holiday"];
export type HolidayFields = components["schemas"]["HolidayFields"];

const CALENDAR = ["school", "calendar"] as const;

function fail(status: number, message: string | undefined, fallback: string): never {
  if (status === 401) throw new SignedOut();
  throw new Error(message ?? fallback);
}

/** Settings → Calendar: the weekdays with trips and the holidays from today on (docs/05 §1). */
export function useCalendar() {
  return useQuery({
    queryKey: CALENDAR,
    queryFn: async () => {
      const { data, error, response } = await api.GET("/api/school/calendar");
      if (error || !data) fail(response.status, error?.message, "Could not load the calendar.");
      return data;
    },
  });
}

export function useSetSchoolDays() {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: async (school_days: number[]) => {
      const { data, error, response } = await api.PUT("/api/school/calendar/school-days", {
        body: { school_days },
      });
      if (error || !data) fail(response.status, error?.message, "Could not save the school days.");
      return data;
    },
    onSuccess: (data) => qc.setQueryData(CALENDAR, data),
  });
}

export function useAddHoliday() {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: async (body: HolidayFields) => {
      const { data, error, response } = await api.POST("/api/school/holidays", { body });
      if (error || !data) fail(response.status, error?.message, "Could not add the holiday.");
      return data;
    },
    onSuccess: () => qc.invalidateQueries({ queryKey: CALENDAR }),
  });
}

export function useRemoveHoliday() {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: async (id: number) => {
      const { error, response } = await api.DELETE("/api/school/holidays/{id}", {
        params: { path: { id } },
      });
      if (error) fail(response.status, error.message, "Could not remove the holiday.");
    },
    onSettled: () => qc.invalidateQueries({ queryKey: CALENDAR }),
  });
}
