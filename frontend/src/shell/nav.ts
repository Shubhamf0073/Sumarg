export type NavGroup = "Operations" | "Transport" | "Insights" | "Settings";

export type NavIconName =
  | "dashboard"
  | "live"
  | "alerts"
  | "incidents"
  | "absences"
  | "requests"
  | "announcements"
  | "trips"
  | "routes"
  | "students"
  | "guardians"
  | "fleet"
  | "reports"
  | "audit"
  | "campuses"
  | "users"
  | "calendar"
  | "settings";

/** A menu item. `perms`: shown if the user holds any of them (docs/05 §2 code names); a UI hint, the API enforces. */
export type NavItem = {
  to: string;
  label: string;
  perms?: string[];
  allCampus?: boolean;
  group?: NavGroup;
  icon?: NavIconName;
};

export const NAV_GROUPS: NavGroup[] = ["Operations", "Transport", "Insights", "Settings"];

/** School nav; screens not yet built show a placeholder. */
export const NAV: NavItem[] = [
  { to: "/dashboard", label: "Dashboard", perms: ["live"], group: "Operations", icon: "dashboard" },
  { to: "/live", label: "Live", perms: ["live"], group: "Operations", icon: "live" },
  { to: "/alerts", label: "Alerts", perms: ["live"], group: "Operations", icon: "alerts" },
  {
    to: "/incidents",
    label: "Incidents",
    perms: ["live"],
    group: "Operations",
    icon: "incidents",
  },
  { to: "/absences", label: "Absences", perms: ["live"], group: "Operations", icon: "absences" },
  { to: "/requests", label: "Requests", perms: ["live"], group: "Operations", icon: "requests" },
  {
    to: "/announcements",
    label: "Announcements",
    perms: ["live"],
    group: "Operations",
    icon: "announcements",
  },
  {
    to: "/trips",
    label: "Trips",
    perms: ["transport", "live"],
    group: "Operations",
    icon: "trips",
  },
  { to: "/routes", label: "Routes", perms: ["transport"], group: "Transport", icon: "routes" },
  { to: "/students", label: "Students", group: "Transport", icon: "students" },
  {
    to: "/guardians",
    label: "Guardians",
    perms: ["transport"],
    group: "Transport",
    icon: "guardians",
  },
  { to: "/fleet", label: "Fleet", perms: ["transport"], group: "Transport", icon: "fleet" },
  { to: "/reports", label: "Reports", perms: ["reports"], group: "Insights", icon: "reports" },
  { to: "/audit", label: "Audit trail", perms: ["reports"], group: "Insights", icon: "audit" },
  {
    to: "/settings/campuses",
    label: "Campuses",
    perms: ["settings", "transport"],
    group: "Settings",
    icon: "campuses",
  },
  {
    to: "/settings/users",
    label: "Users",
    perms: ["settings"],
    group: "Settings",
    icon: "users",
  },
  {
    to: "/settings/calendar",
    label: "Calendar",
    perms: ["settings", "transport"],
    group: "Settings",
    icon: "calendar",
  },
  {
    to: "/settings",
    label: "Student app",
    perms: ["settings"],
    allCampus: true,
    group: "Settings",
    icon: "settings",
  },
];
