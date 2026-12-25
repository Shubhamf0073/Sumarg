import type { components } from "../api/schema";

type Severity = components["schemas"]["InboxAlert"]["severity"];

/** Alert kinds as staff read them (docs/05 §4); an unknown kind shows as is. */
export const ALERT_KIND: Record<string, string> = {
  sos: "SOS",
  overspeed: "Overspeed",
  route_deviation: "Off route",
  late_start: "Late start",
  delay: "Running late",
  unit_offline: "Unit offline",
  power_cut: "Power cut",
  tamper: "Tamper",
  not_dropped: "Not dropped",
  unknown_card: "Unknown card",
  inspection_failed: "Inspection failed",
  left_on_bus: "Left on bus",
  not_on_bus: "Not on the bus",
};

export const SEVERITY_BADGE: Record<Severity, string> = {
  critical: "bd bd-red",
  high: "bd bd-yellow",
  normal: "bd bd-gray",
};

/** High and critical alerts push to staff and chime in the portal (docs/05 §4). */
export function isUrgent(severity: Severity): boolean {
  return severity === "critical" || severity === "high";
}
