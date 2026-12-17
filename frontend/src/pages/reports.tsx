import { useState } from "react";
import { type AuditFilter, type ReportKind, useAudit, useDownloadReport } from "../api/reports";
import { useRoutes } from "../api/routes";
import { formatDate, formatTime, todayIST } from "../lib/dates";
import { Field } from "../shell/field";

const KINDS: [ReportKind, string, string][] = [
  ["boardings", "Boarding attendance", "Every tap and manual mark, voids included"],
  ["trips", "Trip summary", "Start, end, crew, km and children boarded per trip"],
  ["alerts", "Alerts and SOS", "Every alert with acknowledge and resolve times"],
  ["incidents", "Incident register", "Incidents the crew reported, with resolutions"],
];

/** YYYY-MM-DD `days` before `date` (both IST calendar dates). */
function minusDays(date: string, days: number): string {
  const d = new Date(`${date}T00:00:00Z`);
  d.setUTCDate(d.getUTCDate() - days);
  return d.toISOString().slice(0, 10);
}

/**
 * `/reports`: CSV downloads of my scope over IST dates (at most 92 days; docs/04). Opens in Excel (UTF-8 with BOM).
 */
export function ReportsPage() {
  const today = todayIST();
  const [from, setFrom] = useState(minusDays(today, 6));
  const [to, setTo] = useState(today);
  const [route, setRoute] = useState(0);
  const routes = useRoutes();
  const download = useDownloadReport();
  return (
    <>
      <h1 className="fs20 b mb12">Reports</h1>
      <section className="card mb12">
        <div className="card-b row" style={{ gap: 12, flexWrap: "wrap", alignItems: "flex-end" }}>
          <Field label="From">
            <input
              className="inp"
              type="date"
              value={from}
              max={to}
              onChange={(e) => setFrom(e.target.value)}
            />
          </Field>
          <Field label="To">
            <input
              className="inp"
              type="date"
              value={to}
              min={from}
              onChange={(e) => setTo(e.target.value)}
            />
          </Field>
          <Field label="Route">
            <select
              className="sel"
              value={route}
              onChange={(e) => setRoute(Number(e.target.value))}
            >
              <option value={0}>All routes</option>
              {(routes.data ?? []).map((r) => (
                <option key={r.id} value={r.id}>
                  {r.code} {r.name} ({r.direction === "to_school" ? "to school" : "from school"})
                </option>
              ))}
            </select>
          </Field>
        </div>
      </section>
      {download.error && <p role="alert">{download.error.message}</p>}
      <div
        className="g rgrid"
        style={{ gridTemplateColumns: "repeat(auto-fill, minmax(240px, 1fr))", gap: 12 }}
      >
        {KINDS.map(([kind, title, about]) => (
          <section key={kind} className="card" style={{ padding: 16 }}>
            <div className="b fs15">{title}</div>
            <div className="fs12 mut mt4">{about}</div>
            <button
              className="btn btn-primary btn-sm mt12"
              type="button"
              disabled={download.isPending || !from || !to}
              onClick={() => download.mutate({ kind, from, to, route })}
            >
              Download CSV
            </button>
          </section>
        ))}
      </div>
    </>
  );
}

/**
 * `/audit`: every change made in the school, who made it and when, newest first. A campus user sees entries made
 * by users of their campus (docs/05 §2).
 */
export function AuditPage() {
  const [draft, setDraft] = useState<AuditFilter>({ entity: "", action: "" });
  const [filter, setFilter] = useState<AuditFilter>(draft);
  const list = useAudit(filter);
  const rows = list.data?.pages.flatMap((p) => p.items ?? []) ?? [];
  return (
    <>
      <h1 className="fs20 b mb12">Audit trail</h1>
      <form
        className="row mb12"
        style={{ gap: 12, flexWrap: "wrap", alignItems: "flex-end" }}
        onSubmit={(e) => {
          e.preventDefault();
          setFilter({ entity: draft.entity.trim(), action: draft.action.trim() });
        }}
      >
        <Field label="Record type">
          <input
            className="inp"
            maxLength={40}
            placeholder="student"
            value={draft.entity}
            onChange={(e) => setDraft({ ...draft, entity: e.target.value })}
          />
        </Field>
        <Field label="Action">
          <input
            className="inp"
            maxLength={60}
            placeholder="student.exported"
            value={draft.action}
            onChange={(e) => setDraft({ ...draft, action: e.target.value })}
          />
        </Field>
        <button className="btn btn-outline" type="submit">
          Filter
        </button>
      </form>
      {list.error && <p role="alert">{list.error.message}</p>}
      {/* The table scrolls sideways on a phone instead of widening the page. */}
      <section className="card" style={{ overflowX: "auto" }}>
        <table className="tbl">
          <thead>
            <tr>
              <th>Time</th>
              <th>Date</th>
              <th>User</th>
              <th>Action</th>
              <th>Details</th>
            </tr>
          </thead>
          <tbody>
            {list.data && rows.length === 0 && (
              <tr>
                <td colSpan={5} className="mut">
                  No entries here.
                </td>
              </tr>
            )}
            {rows.map((a) => (
              <tr key={a.id}>
                <td className="nowrap">{formatTime(a.at)}</td>
                <td className="nowrap">{formatDate(a.at)}</td>
                <td>
                  {a.actor.name}
                  {a.actor.kind === "guardian" && " (parent)"}
                </td>
                <td className="m5">{a.action}</td>
                <td className="mut">{a.summary}</td>
              </tr>
            ))}
          </tbody>
        </table>
        {list.hasNextPage && (
          <div className="card-b">
            <button
              className="btn btn-outline"
              type="button"
              disabled={list.isFetchingNextPage}
              onClick={() => void list.fetchNextPage()}
            >
              Show older
            </button>
          </div>
        )}
      </section>
    </>
  );
}
