import {
  AlertTriangle,
  BarChart3,
  Bell,
  Building2,
  Bus,
  CalendarDays,
  History,
  Inbox,
  LayoutDashboard,
  type LucideIcon,
  Map as MapIcon,
  Megaphone,
  Menu,
  Radio,
  Route as RouteIcon,
  ShieldCheck,
  Smartphone,
  UserMinus,
  Users,
  UsersRound,
  X,
} from "lucide-react";
import { skipToken, useQuery } from "@tanstack/react-query";
import { useId } from "react";
import { Link, Navigate, NavLink, Outlet, useLocation, useNavigate } from "react-router";
import type { OpenAlert } from "../api/alerts";
import { SignedOut, useLogout, useMe } from "../api/auth";
import type { Dashboard } from "../api/inbox";
import { useFeatures } from "../lib/features";
import { can } from "../lib/perms";
import { AlertBell } from "./alert-bell";
import { navigationSemantics, useNavigationDrawer } from "./drawer";
import { NAV_GROUPS, type NavIconName, type NavItem } from "./nav";
import { SosSiren } from "./sos-siren";
import { PortalThemeToggle } from "./theme";
import { ErrorBanner, SumargMark } from "./ui";

const NAV_ICONS: Record<NavIconName, LucideIcon> = {
  dashboard: LayoutDashboard,
  live: Radio,
  alerts: Bell,
  incidents: AlertTriangle,
  absences: UserMinus,
  requests: Inbox,
  announcements: Megaphone,
  trips: RouteIcon,
  routes: MapIcon,
  students: UsersRound,
  guardians: ShieldCheck,
  fleet: Bus,
  reports: BarChart3,
  audit: History,
  campuses: Building2,
  users: Users,
  calendar: CalendarDays,
  settings: Smartphone,
};

function initials(name?: string | null): string {
  if (!name) return "?";
  const parts = name.trim().split(/\s+/).slice(0, 2);
  return parts.map((p) => p[0]?.toUpperCase() ?? "").join("") || "?";
}

function pageTitle(pathname: string, items: NavItem[]): string {
  if (pathname === "/account") return "Account";
  if (pathname === "/guardians/qr") return "Campus QR code";
  if (pathname.startsWith("/routes/")) return "Route stops";
  if (pathname === "/fleet/crew") return "Fleet · Crew";
  const exact = items.find((n) => n.to === pathname);
  if (exact) return exact.label;
  const prefix = items.find((n) => pathname.startsWith(`${n.to}/`));
  return prefix?.label ?? "Sumarg";
}

export function Shell({ items, brand }: { items: NavItem[]; brand: string }) {
  const me = useMe();
  const features = useFeatures();
  const logout = useLogout();
  const navigate = useNavigate();
  const { pathname } = useLocation();
  const drawer = useNavigationDrawer(!!me.data && !me.error);
  const navigationId = useId();
  // Read live/cached counts reactively without issuing extra network requests.
  const openAlertsCache = useQuery<{ items: OpenAlert[]; more: boolean }>({
    queryKey: ["school", "alerts", "open"],
    queryFn: skipToken,
  });
  const dashboardCache = useQuery<Dashboard>({
    queryKey: ["school", "dashboard"],
    queryFn: skipToken,
  });

  if (me.error instanceof SignedOut) return <Navigate to="/login" replace />;
  if (me.error) {
    return (
      <div className="auth-shell">
        <div className="auth-card">
          <div className="auth-brand">
            <SumargMark size={40} />
            <div>
              <div className="auth-brand-title">Sumarg</div>
              <div className="auth-brand-sub">Campus transport portal</div>
            </div>
          </div>
          <ErrorBanner message={me.error.message} />
        </div>
      </div>
    );
  }
  if (!me.data) {
    return (
      <div className="dk sf-shell" role="status" aria-busy="true" aria-label="Loading portal">
        <aside className="sb" aria-hidden="true">
          <div className="sb-brand">
            <SumargMark size={32} />
            <div className="school-name">
              <div className="skeleton-line" style={{ width: 120, opacity: 0.2 }} />
            </div>
          </div>
          <div className="sb-nav" style={{ display: "grid", gap: 8, alignContent: "start" }}>
            {Array.from({ length: 8 }, (_, i) => (
              // biome-ignore lint/suspicious/noArrayIndexKey: static skeleton placeholders
              <div key={i} className="skeleton-line" style={{ height: 34, opacity: 0.14 }} />
            ))}
          </div>
        </aside>
        <div className="dk-main">
          <header className="tb">
            <div className="skeleton-line" style={{ width: 140 }} />
            <span className="sp" />
            <div className="skeleton-line" style={{ width: 90 }} />
          </header>
          <main className="content" style={{ display: "grid", gap: 14 }}>
            <div className="skeleton-line" style={{ width: 200, height: 24 }} />
            <div className="kpis">
              <div className="skeleton-card" />
              <div className="skeleton-card" />
              <div className="skeleton-card" />
            </div>
          </main>
        </div>
      </div>
    );
  }

  const perms = new Set(me.data.permissions ?? []);
  const allCampus = me.data.user?.campus_id == null;
  const shown = items.filter(
    (n) => (!n.perms || n.perms.some((p) => can(perms, p))) && (!n.allCampus || allCampus),
  );
  const grouped = NAV_GROUPS.map((group) => ({
    group,
    items: shown.filter((n) => (n.group ?? "Operations") === group),
  })).filter((g) => g.items.length > 0);
  const title = pageTitle(pathname, items);

  const openAlertLen = openAlertsCache.data?.items?.length ?? 0;
  const alertsBadge =
    openAlertLen > 0 ? (openAlertsCache.data?.more ? `${openAlertLen}+` : String(openAlertLen)) : null;
  const incidentsCount = dashboardCache.data?.incidents_open ?? 0;
  const requestsCount = dashboardCache.data?.requests_open ?? 0;

  return (
    <div className="dk sf-shell">
      <div
        id={navigationId}
        {...navigationSemantics("Campus navigation")[drawer.open ? "drawer" : "sidebar"]}
        ref={drawer.sidebar}
        className={drawer.open ? "sb open" : "sb"}
        inert={drawer.mobile && !drawer.open}
      >
        <div className="sb-brand">
          <SumargMark size={32} />
          <div className="school-name">
            <div className="t1" title={me.data.school.name || brand}>
              {me.data.school.name || brand}
            </div>
            <div className="t2">Sumarg</div>
          </div>
          {drawer.open && (
            <button
              className="drawer-close"
              type="button"
              onClick={drawer.close}
              aria-label="Close drawer"
            >
              <X size={20} aria-hidden="true" />
            </button>
          )}
        </div>
        <nav className="sb-nav" aria-label="Primary">
          {grouped.map(({ group, items: groupItems }) => (
            <div key={group} className="sb-group">
              <div className="sb-group-label">{group}</div>
              {groupItems.map((n) => {
                const Icon = n.icon ? NAV_ICONS[n.icon] : null;
                const badge =
                  n.to === "/alerts" && alertsBadge
                    ? { text: alertsBadge, cls: "sb-badge sb-badge-red" }
                    : n.to === "/incidents" && incidentsCount > 0
                      ? { text: String(incidentsCount), cls: "sb-badge sb-badge-cobalt" }
                      : n.to === "/requests" && requestsCount > 0
                        ? { text: String(requestsCount), cls: "sb-badge sb-badge-cobalt" }
                        : null;
                return (
                  <NavLink
                    key={n.to}
                    to={n.to}
                    onClick={drawer.close}
                    className={({ isActive }) => `sb-item ${isActive ? "active" : ""}`}
                  >
                    {Icon && <Icon size={17} aria-hidden="true" />}
                    <span>{n.label}</span>
                    {badge && <span className={badge.cls}>{badge.text}</span>}
                  </NavLink>
                );
              })}
            </div>
          ))}
        </nav>
      </div>
      {drawer.open && (
        <div ref={drawer.backdrop} className="drawer-backdrop no-print" aria-hidden="true" />
      )}
      <div className="dk-main">
        <header className="tb" inert={drawer.open}>
          <button
            type="button"
            className="ibtn menu-btn"
            ref={drawer.toggle}
            aria-label="Open navigation"
            aria-expanded={drawer.open}
            aria-controls={navigationId}
            onClick={drawer.show}
          >
            <Menu size={20} aria-hidden="true" />
          </button>
          <span className="tb-title">{title}</span>
          <span className="sp" />
          {me.data.read_only && <span className="ro-pill">Read-only</span>}
          <PortalThemeToggle />
          <AlertBell enabled={can(perms, "live")} readOnly={!!me.data.read_only} />
          <Link
            className="tb-account"
            to="/account"
            title={me.data.user?.name ? `${me.data.user.name} — Change password` : "Account"}
          >
            <span className="tb-avatar" aria-hidden="true">
              {initials(me.data.user?.name)}
            </span>
            <span className="tb-account-name">{me.data.user?.name}</span>
          </Link>
          <button
            className="btn btn-sm btn-outline"
            type="button"
            disabled={logout.isPending}
            onClick={() =>
              logout.mutate(undefined, { onSettled: () => navigate("/login", { replace: true }) })
            }
          >
            Sign out
          </button>
        </header>
        <main className="content" inert={drawer.open}>
          <Outlet />
        </main>
        <SosSiren enabled={features.sos && can(perms, "live")} readOnly={!!me.data.read_only} />
      </div>
    </div>
  );
}
