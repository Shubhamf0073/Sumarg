import type { ReactNode } from "react";
import { useNavigate } from "react-router";
import { useDashboard } from "../api/inbox";

type Tone = "blue" | "green" | "purple" | "orange" | "red" | "teal";

function Kpi(props: {
  tone: Tone;
  glyph: string;
  value: number | string;
  label: string;
  foot?: ReactNode;
  to: string;
}) {
  const nav = useNavigate();
  return (
    <button
      type="button"
      className={`kpi k-${props.tone} clk`}
      style={{ textAlign: "left", font: "inherit" }}
      onClick={() => nav(props.to)}
    >
      <div className="kpi-ic" aria-hidden>
        {props.glyph}
      </div>
      <div>
        <div className="kpi-v">{props.value}</div>
        <div className="kpi-l">{props.label}</div>
      </div>
      <div className="kpi-f">{props.foot}</div>
    </button>
  );
}

/**
 * `/dashboard`: today at a glance in my scope (docs/04 `GET /school/dashboard`) — open alerts, today's trips, buses
 * online, and what waits for staff (incidents, parent requests, absences). Loaded on open; Refresh reloads.
 */
export function DashboardPage() {
  const dash = useDashboard();
  const c = dash.data;
  return (
    <>
      <div className="row mb12" style={{ justifyContent: "space-between", alignItems: "center" }}>
        <div>
          <h1 className="fs20 b">Dashboard</h1>
          <p className="mut">Today's school transport at a glance.</p>
        </div>
        <button
          className="btn btn-outline"
          type="button"
          disabled={dash.isFetching}
          onClick={() => dash.refetch()}
        >
          Refresh
        </button>
      </div>
      {dash.error && <p role="alert">{dash.error.message}</p>}
      {c && (
        <div
          className="kpis"
          style={{ gridTemplateColumns: "repeat(auto-fit, minmax(210px, 1fr))" }}
        >
          <Kpi
            tone={c.alerts.critical > 0 ? "red" : "orange"}
            glyph="!"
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
            tone="blue"
            glyph="▶"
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
            tone="green"
            glyph="●"
            value={`${c.buses.online} / ${c.buses.active}`}
            label="Buses online"
            to="/live"
            foot={<span>Units reporting now</span>}
          />
          <Kpi
            tone="purple"
            glyph="✎"
            value={c.requests_open}
            label="Parent requests"
            to="/requests"
            foot={<span>Waiting for a decision</span>}
          />
          <Kpi
            tone="teal"
            glyph="–"
            value={c.absences_today}
            label="Absent today"
            to="/absences"
            foot={<span>Marked by parents</span>}
          />
          <Kpi
            tone="orange"
            glyph="⚠"
            value={c.incidents_open}
            label="Open incidents"
            to="/incidents"
            foot={<span>Open or in progress</span>}
          />
        </div>
      )}
    </>
  );
}
