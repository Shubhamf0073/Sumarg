import {
  AlertTriangle,
  BarChart3,
  Bell,
  Bus,
  Inbox,
  Map as MapIcon,
  Megaphone,
  Navigation,
  Radio,
  RefreshCw,
  Route as RouteIcon,
  ShieldAlert,
  UserMinus,
  UsersRound,
} from "lucide-react";
import type { ReactNode } from "react";
import { Link, useNavigate } from "react-router";
import { useMe } from "../api/auth";
import { useDashboard } from "../api/inbox";
import { can } from "../lib/perms";
import { useVocab } from "../lib/vocab";
import { ErrorBanner, LoadingCards, PageHeader } from "../shell/ui";

type KpiDot = "red" | "amber" | "live";

function Kpi(props: {
  icon: ReactNode;
  value: number | string;
  label: string;
  foot?: ReactNode;
  to: string;
  dot?: KpiDot;
}) {
  const nav = useNavigate();
  return (
    <button type="button" className="kpi clk" onClick={() => nav(props.to)}>
      <div className="kpi-top">
        <div className="kpi-label-wrap">
          {props.dot && (
            <span
              className={
                props.dot === "live"
                  ? "dotc live-pulse"
                  : props.dot === "red"
                    ? "dotc dotc-red"
                    : "dotc dotc-amber"
              }
              aria-hidden="true"
            />
          )}
          <span className="kpi-l">{props.label}</span>
        </div>
        <div className="kpi-ic" aria-hidden="true">
          {props.icon}
        </div>
      </div>
      <div className="kpi-v">{props.value}</div>
      <div className="kpi-f">{props.foot}</div>
    </button>
  );
}

const QUICK_LINKS = [
  { to: "/live", label: "Live fleet", icon: Radio, perms: ["live"] },
  { to: "/alerts", label: "Alerts inbox", icon: Bell, perms: ["live"] },
  { to: "/trips", label: "Today's trips", icon: RouteIcon, perms: ["transport", "live"] },
  { to: "/announcements", label: "Announcements", icon: Megaphone, perms: ["live"] },
  { to: "/routes", label: "Routes & stops", icon: MapIcon, perms: ["transport"] },
  { to: "/students", label: "Students", icon: UsersRound },
  { to: "/fleet", label: "Vehicles & crew", icon: Bus, perms: ["transport"] },
  { to: "/reports", label: "Reports", icon: BarChart3, perms: ["reports"] },
] as const;

/**
 * `/dashboard`: today at a glance in my scope (docs/04 `GET /school/dashboard`) — open alerts, today's trips, buses
 * online, and what waits for staff (incidents, parent requests, absences). Loaded on open; Refresh reloads.
 */
export function DashboardPage() {
  const me = useMe();
  const v = useVocab();
  const dash = useDashboard();
  const c = dash.data;
  const perms = new Set(me.data?.permissions ?? []);
  const links = QUICK_LINKS.filter((l) => !("perms" in l) || l.perms.some((p) => can(perms, p)));

  return (
    <>
      <PageHeader
        title="Dashboard"
        subtitle={`Today's ${v.destLower} transport at a glance.`}
        actions={
          <button
            className="btn btn-outline"
            type="button"
            disabled={dash.isFetching}
            onClick={() => dash.refetch()}
          >
            <RefreshCw
              size={15}
              className={dash.isFetching ? "sf-spin" : undefined}
              aria-hidden="true"
            />
            Refresh
          </button>
        }
      />
      {dash.error && <ErrorBanner message={dash.error.message} />}
      {dash.isPending && !c && <LoadingCards count={6} />}
      {c && (
        <div className="kpis">
          <Kpi
            dot={c.alerts.critical > 0 ? "red" : c.alerts.open > 0 ? "amber" : undefined}
            icon={<AlertTriangle size={16} />}
            value={c.alerts.open}
            label="Open alerts"
            to="/alerts"
            foot={
              <>
                <span className={c.alerts.critical ? "c-red b" : undefined}>
                  {c.alerts.critical} critical
                </span>
                <span className="sep" />
                <span>{c.alerts.high} high</span>
              </>
            }
          />
          <Kpi
            icon={<Navigation size={16} />}
            value={c.trips.started}
            label="Trips running"
            to="/trips"
            foot={
              <>
                <span>{c.trips.scheduled} to start</span>
                <span className="sep" />
                <span>{c.trips.completed} done</span>
                {c.trips.cancelled > 0 && (
                  <>
                    <span className="sep" />
                    <span>{c.trips.cancelled} cancelled</span>
                  </>
                )}
              </>
            }
          />
          <Kpi
            dot={c.buses.online > 0 ? "live" : undefined}
            icon={<Radio size={16} />}
            value={`${c.buses.online} / ${c.buses.active}`}
            label="Buses online"
            to="/live"
            foot={<span>Units reporting now</span>}
          />
          <Kpi
            icon={<Inbox size={16} />}
            value={c.requests_open}
            label="Parent requests"
            to="/requests"
            foot={<span>Waiting for a decision</span>}
          />
          <Kpi
            icon={<UserMinus size={16} />}
            value={c.absences_today}
            label="Absent today"
            to="/absences"
            foot={<span>Marked by parents</span>}
          />
          <Kpi
            icon={<ShieldAlert size={16} />}
            value={c.incidents_open}
            label="Open incidents"
            to="/incidents"
            foot={<span>Open or in progress</span>}
          />
        </div>
      )}
      {links.length > 0 && (
        <section className="card mt16">
          <div className="card-h">
            <span className="card-t">Quick links</span>
          </div>
          <div className="card-b">
            <div className="quick-links">
              {links.map((l) => {
                const Icon = l.icon;
                return (
                  <Link key={l.to} className="quick-link" to={l.to}>
                    <Icon size={17} aria-hidden="true" />
                    <span>{l.label}</span>
                  </Link>
                );
              })}
            </div>
          </div>
        </section>
      )}
    </>
  );
}
