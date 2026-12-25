import type { InboxAlert } from "../api/staff";
import type { StringKey } from "../i18n";

const KINDS = [
  "sos",
  "overspeed",
  "route_deviation",
  "late_start",
  "delay",
  "unit_offline",
  "power_cut",
  "tamper",
  "not_dropped",
  "unknown_card",
  "inspection_failed",
  "left_on_bus",
  "not_on_bus",
] as const;

/** The alert kind's name in the app's language; a kind this build doesn't know yet reads "Bus alert". */
export function kindKey(kind: string): StringKey {
  return (KINDS as readonly string[]).includes(kind)
    ? (`alert.kind.${kind}` as StringKey)
    : "alert.kind.other";
}

/** The colour of the alert's severity on its card (the portal's: critical red, high amber). */
export function severityTone(severity: InboxAlert["severity"]): "red" | "amber" | "sub" {
  if (severity === "critical") return "red";
  if (severity === "high") return "amber";
  return "sub";
}

type Ref = { id: number; label: string } | null | undefined;

/** "Bus 12 · R-01": where the alert is, as much of it as is known (the server sends null for none). */
export function where(a: { bus: Ref; route: Ref }): string {
  return [a.bus?.label, a.route?.label].filter(Boolean).join(" · ");
}

/** The alert a tapped push names (`?alert=<id>`), or null. */
export function alertParam(v: string | string[] | undefined): number | null {
  const s = Array.isArray(v) ? v[0] : v;
  return s && /^[1-9]\d{0,17}$/.test(s) ? Number(s) : null;
}

/** The alert a staff push opens: the inbox, with that alert picked out when the push names one. */
export function staffDeepLink(
  data: Record<string, unknown>,
): { pathname: string; params?: Record<string, string> } | null {
  if (data.screen !== "alert") return null;
  const v = data.alert_id;
  const id = typeof v === "number" || typeof v === "string" ? alertParam(String(v)) : null;
  return id
    ? { pathname: "/(staff)/staff-alerts", params: { alert: String(id) } }
    : { pathname: "/(staff)/staff-alerts" };
}
