import { useInfiniteQuery, useMutation } from "@tanstack/react-query";
import { SignedOut } from "./auth";
import { api } from "./client";
import type { components } from "./schema";

/** M6.2: CSV reports, a student's data export (audited) and the audit trail (docs/04). */
export type AuditEntry = components["schemas"]["AuditEntry"];
export type ReportKind = "boardings" | "trips" | "alerts" | "incidents";
export type AuditFilter = { entity: string; action: string };

function fail(status: number, message: string | undefined, fallback: string): never {
  if (status === 401) throw new SignedOut();
  throw new Error(message ?? fallback);
}

/** The message of a CSV call's JSON error (openapi-fetch parses error bodies itself; a Blob if it didn't). */
async function errorOf(err: unknown): Promise<string | undefined> {
  if (err instanceof Blob) {
    try {
      return (JSON.parse(await err.text()) as { message?: string }).message;
    } catch {
      return undefined;
    }
  }
  if (err && typeof err === "object" && "message" in err && typeof err.message === "string") {
    return err.message;
  }
  return undefined;
}

/** Saves blob under the server's Content-Disposition filename. */
function save(blob: Blob, response: Response, fallback: string) {
  const name = /filename="([^"]+)"/.exec(response.headers.get("Content-Disposition") ?? "")?.[1];
  const url = URL.createObjectURL(blob);
  const a = document.createElement("a");
  a.href = url;
  a.download = name ?? fallback;
  a.click();
  URL.revokeObjectURL(url);
}

export type ReportRequest = { kind: ReportKind; from: string; to: string; route: number };

/** Downloads a report CSV (IST dates from … to, at most 92 days; route 0 = all). */
export function useDownloadReport() {
  return useMutation({
    mutationFn: async ({ kind, from, to, route }: ReportRequest) => {
      const { data, error, response } = await api.GET("/api/school/reports/{kind}.csv", {
        params: { path: { kind }, query: { from, to, route } },
        parseAs: "blob",
      });
      if (!response.ok || !(data instanceof Blob)) {
        fail(response.status, await errorOf(error), "Could not build the report.");
      }
      save(data, response, `${kind}.csv`);
    },
  });
}

/** A student's records for a parent's request: boardings with trip times. Written to the audit trail. */
export function useExportStudent() {
  return useMutation({
    mutationFn: async (id: number) => {
      const { data, error, response } = await api.POST("/api/school/students/{id}/export.csv", {
        params: { path: { id } },
        parseAs: "blob",
      });
      if (!response.ok || !(data instanceof Blob)) {
        fail(response.status, await errorOf(error), "Could not export the student's records.");
      }
      save(data, response, `student_${id}.csv`);
    },
  });
}

const PAGE = 50;

/** Audit trail, newest first; exact entity/action filters ("" = any). */
export function useAudit(f: AuditFilter) {
  return useInfiniteQuery({
    queryKey: ["school", "audit", f],
    initialPageParam: 0,
    queryFn: async ({ pageParam }) => {
      const { data, error, response } = await api.GET("/api/school/audit", {
        params: {
          query: {
            before: pageParam,
            limit: PAGE,
            ...(f.entity ? { entity: f.entity } : {}),
            ...(f.action ? { action: f.action } : {}),
          },
        },
      });
      if (error || !data) fail(response.status, error?.message, "Could not load the audit trail.");
      return data;
    },
    getNextPageParam: (last) => last.next ?? undefined,
  });
}
