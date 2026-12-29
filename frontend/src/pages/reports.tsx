import { Download, History } from "lucide-react";
import { useState } from "react";
import { type AuditFilter, type ReportKind, useAudit, useDownloadReport } from "../api/reports";
import { useRoutes } from "../api/routes";
import { formatDate, formatTime, todayIST } from "../lib/dates";
import { Field } from "../shell/field";
import { EmptyState, ErrorBanner, LoadingTable, PageHeader, TableWrap } from "../shell/ui";

const KINDS: [ReportKind, string, string][] = [
  ["boardings", "Boarding attendance", "Every card read and manual mark, voids included"],
  ["trips", "Trip summary", "Start, end, crew, km and students boarded per trip"],
  ["alerts", "Alerts", "Every alert with acknowledge and resolve times"],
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
      <PageHeader
        title="Reports"
        subtitle="Download CSV exports over IST dates (up to 92 days at a time)."
      />
      <section className="card card-b mb16">
        <div className="form-grid">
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
      {download.error && <ErrorBanner message={download.error.message} />}
      <div className="rgrid">
        {KINDS.map(([kind, title, about]) => (
          <section
            key={kind}
            className="card card-pad"
            style={{ display: "flex", flexDirection: "column", gap: 10 }}
          >
            <div>
              <div className="b fs15">{title}</div>
              <div className="fs13 mut mt4">{about}</div>
            </div>
            <div style={{ marginTop: "auto", paddingTop: 4 }}>
              <button
                className="btn btn-primary btn-sm"
                type="button"
                disabled={download.isPending || !from || !to}
                onClick={() => download.mutate({ kind, from, to, route })}
              >
                <Download size={14} aria-hidden="true" />
                Download CSV
              </button>
            </div>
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
      <PageHeader
        title="Audit trail"
        subtitle="Chronological record of changes and exports in your scope."
      />
      <form
        className="filter-bar"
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
      {list.error && <ErrorBanner message={list.error.message} />}
      <section className="card">
        {list.isPending && !list.data ? (
          <LoadingTable rows={6} cols={5} />
        ) : list.data && rows.length === 0 ? (
          <EmptyState
            icon={<History size={22} />}
            title="No entries here"
            description="Audit events matching your filter will appear here."
          />
        ) : (
          <TableWrap>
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
                {rows.map((a) => (
                  <tr key={a.id}>
                    <td className="nowrap num">{formatTime(a.at)}</td>
                    <td className="nowrap num">{formatDate(a.at)}</td>
                    <td>
                      {a.actor.name}
                      {a.actor.kind === "guardian" && <span className="mut fs12"> (parent)</span>}
                    </td>
                    <td className="m5 nowrap">{a.action}</td>
                    <td className="mut">{a.summary}</td>
                  </tr>
                ))}
              </tbody>
            </table>
          </TableWrap>
        )}
        {list.hasNextPage && (
          <div className="card-b" style={{ borderTop: "1px solid var(--line)" }}>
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
