import { createBrowserRouter, Navigate } from "react-router";
import { AbsencesPage } from "./pages/absences";
import { AccountPage } from "./pages/account";
import { AlertsPage } from "./pages/alerts";
import { AnnouncementsPage } from "./pages/announcements";
import { CalendarPage } from "./pages/calendar";
import { CampusesPage } from "./pages/campuses";
import { CrewPage } from "./pages/crew";
import { DashboardPage } from "./pages/dashboard";
import { FleetPage } from "./pages/fleet";
import { GuardiansPage } from "./pages/guardians";
import { IncidentsPage } from "./pages/incidents";
import { InvitePage } from "./pages/invite";
import { Login } from "./pages/login";
import { Placeholder } from "./pages/placeholder";
import { RequestsPage } from "./pages/requests";
import { RoutesPage } from "./pages/routes";
import { SetPassword } from "./pages/set-password";
import { SettingsPage } from "./pages/settings";
import { StudentsPage } from "./pages/students";
import { TripsPage } from "./pages/trips";
import { UsersPage } from "./pages/users";
import { NAV } from "./shell/nav";
import { Shell } from "./shell/shell";

/** Screens with their own page; the rest of NAV shows a placeholder. */
const BUILT = new Set([
  "/settings",
  "/settings/campuses",
  "/settings/users",
  "/settings/calendar",
  "/fleet",
  "/routes",
  "/students",
  "/guardians",
  "/trips",
  "/live",
  "/dashboard",
  "/alerts",
  "/incidents",
  "/absences",
  "/requests",
  "/announcements",
  "/reports",
  "/audit",
]);

/** School portal at `/`, Previa superadmin at `/admin` (lazy chunk, own shell). */
export const router = createBrowserRouter([
  { path: "/login", element: <Login /> },
  { path: "/set-password", element: <SetPassword /> },
  // Public: the page the invite SMS and QR open (school code only).
  { path: "/i/:code", element: <InvitePage /> },
  {
    path: "/",
    element: <Shell items={NAV} brand="School Transport" />,
    children: [
      { index: true, element: <Navigate to="/dashboard" replace /> },
      { path: "dashboard", element: <DashboardPage /> },
      { path: "alerts", element: <AlertsPage /> },
      { path: "incidents", element: <IncidentsPage /> },
      { path: "absences", element: <AbsencesPage /> },
      { path: "requests", element: <RequestsPage /> },
      { path: "announcements", element: <AnnouncementsPage /> },
      { path: "settings/campuses", element: <CampusesPage /> },
      { path: "routes", element: <RoutesPage /> },
      {
        // The map editor (and Google Maps with it) is a lazy chunk.
        path: "routes/:id",
        lazy: async () => {
          const m = await import("./pages/route-editor");
          return { Component: m.RouteEditorPage };
        },
      },
      { path: "students", element: <StudentsPage /> },
      { path: "guardians", element: <GuardiansPage /> },
      {
        // The QR encoder is only needed here, so it stays out of the main chunk.
        path: "guardians/qr",
        lazy: async () => {
          const m = await import("./pages/school-qr");
          return { Component: m.SchoolQrPage };
        },
      },
      { path: "fleet", element: <FleetPage /> },
      { path: "fleet/crew", element: <CrewPage /> },
      { path: "settings/users", element: <UsersPage /> },
      { path: "settings/calendar", element: <CalendarPage /> },
      { path: "settings", element: <SettingsPage /> },
      { path: "trips", element: <TripsPage /> },
      {
        // The live map (and Google Maps with it) is a lazy chunk.
        path: "live",
        lazy: async () => {
          const m = await import("./pages/live");
          return { Component: m.LivePage };
        },
      },
      {
        // Reports and the audit trail are a lazy chunk (frontend rules: reports stay out of the main chunk).
        path: "reports",
        lazy: async () => {
          const m = await import("./pages/reports");
          return { Component: m.ReportsPage };
        },
      },
      {
        path: "audit",
        lazy: async () => {
          const m = await import("./pages/reports");
          return { Component: m.AuditPage };
        },
      },
      { path: "account", element: <AccountPage /> },
      ...NAV.filter((n) => !BUILT.has(n.to)).map((n) => ({
        path: n.to.slice(1),
        element: <Placeholder title={n.label} />,
      })),
    ],
  },
  {
    path: "/admin/*",
    lazy: async () => {
      const m = await import("./admin/routes");
      return { Component: m.AdminRoutes };
    },
  },
  { path: "*", element: <Navigate to="/" replace /> },
]);
