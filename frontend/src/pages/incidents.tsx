import { AlertTriangle } from "lucide-react";
import { useState } from "react";
import { useMe } from "../api/auth";
import {
  type Incident,
  type IncidentStatus,
  useIncidents,
  useSetIncidentStatus,
} from "../api/inbox";
import { formatDate, formatTime } from "../lib/dates";
import { can } from "../lib/perms";
import { Field } from "../shell/field";
import { EmptyState, ErrorBanner, LoadingTable, PageHeader } from "../shell/ui";

const KIND: Record<Incident["kind"], string> = {
  breakdown: "Breakdown",
  accident: "Accident",
  medical: "Medical",
  student_issue: "Student issue",
  traffic: "Traffic",
  harassment: "Harassment",
  other: "Other",
};

const STATUS: Record<Incident["status"], [string, string]> = {
  open: ["Open", "bd bd-red"],
  in_progress: ["In progress", "bd bd-yellow"],
  resolved: ["Resolved", "bd bd-green"],
};

const FILTERS: [IncidentStatus, string][] = [
  ["active", "Needs action"],
  ["open", "Open"],
  ["in_progress", "In progress"],
  ["resolved", "Resolved"],
];

/**
 * `/incidents`: what drivers and attendants reported from the app (docs/05 §4), in my scope. Mark one in progress,
 * or resolved with what was done (final).
 */
export function IncidentsPage() {
  const me = useMe();
  const canAct = can(new Set(me.data?.permissions ?? []), "live") && !me.data?.read_only;
  const [status, setStatus] = useState<IncidentStatus>("active");
  const list = useIncidents(status);
  const rows = list.data?.pages.flatMap((p) => p.items ?? []) ?? [];
  return (
    <>
      <PageHeader
        title="Incidents"
        subtitle="Reports submitted by drivers and attendants from the crew app."
      />
      <div className="filter-bar">
        {FILTERS.map(([k, label]) => (
          <button
            key={k}
            type="button"
            className={status === k ? "chipf on" : "chipf"}
            onClick={() => setStatus(k)}
          >
            {label}
          </button>
        ))}
      </div>
      {list.error && <ErrorBanner message={list.error.message} />}
      <section className="card">
        {list.isPending && !list.data ? (
          <LoadingTable rows={4} cols={3} />
        ) : list.data && rows.length === 0 ? (
          <EmptyState
            icon={<AlertTriangle size={22} />}
            title="No incidents here"
            description="Crew reports matching this filter will appear here."
          />
        ) : (
          <div className="card-b feed-list">
            {rows.map((i) => (
              <IncidentCard key={i.id} incident={i} canAct={canAct} />
            ))}
          </div>
        )}
        {list.hasNextPage && (
          <div className="card-b" style={{ borderTop: "1px solid var(--line)" }}>
            <button
              className="btn btn-outline"
              type="button"
              disabled={list.isFetchingNextPage}
              onClick={() => list.fetchNextPage()}
            >
              Show older
            </button>
          </div>
        )}
      </section>
    </>
  );
}

function IncidentCard({ incident: i, canAct }: { incident: Incident; canAct: boolean }) {
  const set = useSetIncidentStatus();
  const [resolution, setResolution] = useState("");
  const [label, cls] = STATUS[i.status];
  return (
    <article className="feed-item">
      <div className="row" style={{ gap: 8, flexWrap: "wrap" }}>
        <span className="b fs14">{KIND[i.kind]}</span>
        <span className={cls}>{label}</span>
        <span className="mut fs12 num">
          {formatDate(i.at)} {formatTime(i.at)} · {i.reported_by.label}
          {i.bus && ` · ${i.bus.label}`}
          {i.route && ` · ${i.route.label}`}
          {i.photos > 0 && ` · ${i.photos} photo${i.photos > 1 ? "s" : ""}`}
        </span>
      </div>
      <p style={{ margin: "8px 0", whiteSpace: "pre-wrap", color: "var(--ink-2)" }}>
        {i.description}
      </p>
      {i.resolution && (
        <p className="mut fs13 mb8">
          <span className="sb6">Resolution:</span> {i.resolution}
        </p>
      )}
      {canAct && i.status !== "resolved" && (
        <form
          className="inline-form mt8"
          onSubmit={(e) => {
            e.preventDefault();
            set.mutate({ id: i.id, from_status: i.status, status: "resolved", resolution });
          }}
        >
          {i.status === "open" && (
            <button
              className="btn btn-outline"
              type="button"
              disabled={set.isPending}
              onClick={() => set.mutate({ id: i.id, from_status: "open", status: "in_progress" })}
            >
              Mark in progress
            </button>
          )}
          <div style={{ flex: "1 1 240px", minWidth: 0 }}>
            <Field label="Resolution">
              <input
                className="inp"
                required
                maxLength={500}
                placeholder="Replacement bus sent"
                value={resolution}
                onChange={(e) => setResolution(e.target.value)}
              />
            </Field>
          </div>
          <button className="btn btn-primary" type="submit" disabled={set.isPending}>
            Resolve
          </button>
        </form>
      )}
      {set.error && <ErrorBanner className="mt8" message={set.error.message} />}
    </article>
  );
}
