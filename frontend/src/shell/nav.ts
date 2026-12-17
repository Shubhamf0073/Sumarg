/** A menu item. `perms`: shown if the user holds any of them (docs/05 §2 code names); a UI hint, the API enforces. */
export type NavItem = { to: string; label: string; perms?: string[] };

/** School nav; screens not yet built show a placeholder. */
export const NAV: NavItem[] = [
  { to: "/dashboard", label: "Dashboard", perms: ["live"] },
  { to: "/live", label: "Live", perms: ["live"] },
  { to: "/alerts", label: "Alerts", perms: ["live"] },
  { to: "/incidents", label: "Incidents", perms: ["live"] },
  { to: "/absences", label: "Absences", perms: ["live"] },
  { to: "/requests", label: "Requests", perms: ["live"] },
  { to: "/announcements", label: "Announcements", perms: ["live"] },
  { to: "/trips", label: "Trips", perms: ["transport", "live"] },
  { to: "/routes", label: "Routes", perms: ["transport"] },
  { to: "/students", label: "Students" },
  { to: "/guardians", label: "Guardians", perms: ["transport"] },
  { to: "/fleet", label: "Fleet", perms: ["transport"] },
  { to: "/reports", label: "Reports", perms: ["reports"] },
  { to: "/audit", label: "Audit trail", perms: ["reports"] },
  { to: "/settings/campuses", label: "Campuses", perms: ["settings", "transport"] },
  { to: "/settings/users", label: "Users", perms: ["settings"] },
  { to: "/settings/calendar", label: "Calendar", perms: ["settings", "transport"] },
];
