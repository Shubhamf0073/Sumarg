import { Building2, Cpu, CreditCard, type LucideIcon, Menu, X } from "lucide-react";
import { useId } from "react";
import { Navigate, NavLink, Outlet, useLocation, useNavigate } from "react-router";
import { useAdminLogout, useAdminMe } from "../api/admin";
import { SignedOut } from "../api/auth";
import { navigationSemantics, useNavigationDrawer } from "../shell/drawer";
import type { NavItem } from "../shell/nav";
import { PortalThemeToggle } from "../shell/theme";
import { BrandMark, ErrorBanner } from "../shell/ui";

const ADMIN_ICONS: Record<string, LucideIcon> = {
  "/admin/schools": Building2,
  "/admin/units": Cpu,
  "/admin/billing": CreditCard,
};

function adminTitle(pathname: string, items: NavItem[]): string {
  if (pathname === "/admin/schools/new") return "New school";
  if (pathname.startsWith("/admin/schools/")) return "School";
  if (pathname.startsWith("/admin/units/")) return "Unit";
  return items.find((n) => pathname === n.to || pathname.startsWith(`${n.to}/`))?.label ?? "Admin";
}

/** The /admin frame: the Previa staff session, not a school's (signed out → /admin/login). */
export function AdminShell({ items }: { items: NavItem[] }) {
  const me = useAdminMe();
  const logout = useAdminLogout();
  const navigate = useNavigate();
  const { pathname } = useLocation();
  const drawer = useNavigationDrawer(!!me.data && !me.error);
  const navigationId = useId();

  if (me.error instanceof SignedOut) return <Navigate to="/admin/login" replace />;
  if (me.error) {
    return (
      <div className="auth-shell">
        <div className="auth-card">
          <div className="auth-brand">
            <BrandMark size="lg" />
            <div>
              <div className="auth-brand-title">Previa Admin</div>
              <div className="auth-brand-sub">Sumarg</div>
            </div>
          </div>
          <ErrorBanner message={me.error.message} />
        </div>
      </div>
    );
  }
  if (!me.data) {
    return (
      <div className="dk sf-shell" role="status" aria-busy="true" aria-label="Loading admin">
        <aside className="sb" aria-hidden="true">
          <div className="sb-brand">
            <BrandMark />
            <div className="school-name">
              <div className="skeleton-line" style={{ width: 110, opacity: 0.2 }} />
            </div>
          </div>
        </aside>
        <div className="dk-main">
          <header className="tb">
            <div className="skeleton-line" style={{ width: 120 }} />
          </header>
          <main className="content">
            <div className="skeleton-line" style={{ width: 180, height: 24 }} />
          </main>
        </div>
      </div>
    );
  }

  return (
    <div className="dk sf-shell">
      <div
        id={navigationId}
        {...navigationSemantics("Admin navigation")[drawer.open ? "drawer" : "sidebar"]}
        ref={drawer.sidebar}
        className={drawer.open ? "sb open" : "sb"}
        inert={drawer.mobile && !drawer.open}
      >
        <div className="sb-brand">
          <BrandMark />
          <div className="school-name">
            <div className="t1">Previa Admin</div>
            <div className="t2">
              Sumarg <span className="sb-env-pill">Platform</span>
            </div>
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
        <nav className="sb-nav" aria-label="Admin">
          <div className="sb-group">
            <div className="sb-group-label">Platform</div>
            {items.map((n) => {
              const Icon = ADMIN_ICONS[n.to];
              return (
                <NavLink
                  key={n.to}
                  to={n.to}
                  onClick={drawer.close}
                  className={({ isActive }) => `sb-item ${isActive ? "active" : ""}`}
                >
                  {Icon && <Icon size={17} aria-hidden="true" />}
                  <span>{n.label}</span>
                </NavLink>
              );
            })}
          </div>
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
          <span className="tb-title">{adminTitle(pathname, items)}</span>
          <span className="sp" />
          <PortalThemeToggle />
          <span className="mut fs13 nowrap">
            {me.data.name} · {me.data.role}
          </span>
          <button
            className="btn btn-sm btn-outline"
            type="button"
            disabled={logout.isPending}
            onClick={() =>
              logout.mutate(undefined, {
                onSettled: () => navigate("/admin/login", { replace: true }),
              })
            }
          >
            Sign out
          </button>
        </header>
        <main className="content" inert={drawer.open}>
          <Outlet />
        </main>
      </div>
    </div>
  );
}
