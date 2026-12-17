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
      <h1 className="fs20 b mb12">Incidents</h1>
      <div className="row mb12" style={{ gap: 8, flexWrap: "wrap" }}>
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
      {list.error && <p role="alert">{list.error.message}</p>}
      <section className="card">
        <div className="card-b" style={{ display: "grid", gap: 12 }}>
          {list.data && rows.length === 0 && <p className="mut">No incidents here.</p>}
          {rows.map((i) => (
            <IncidentCard key={i.id} incident={i} canAct={canAct} />
          ))}
          {list.hasNextPage && (
            <button
              className="btn btn-outline"
              type="button"
              disabled={list.isFetchingNextPage}
              onClick={() => list.fetchNextPage()}
            >
              Show older
            </button>
          )}
        </div>
      </section>
    </>
  );
}

function IncidentCard({ incident: i, canAct }: { incident: Incident; canAct: boolean }) {
  const set = useSetIncidentStatus();
  const [resolution, setResolution] = useState("");
  const [label, cls] = STATUS[i.status];
  return (
    <article style={{ borderBottom: "1px solid var(--line, #e5e7eb)", paddingBottom: 12 }}>
      <div className="row" style={{ gap: 8, alignItems: "center", flexWrap: "wrap" }}>
        <span className="b">{KIND[i.kind]}</span>
        <span className={cls}>{label}</span>
        <span className="mut fs12">
          {formatDate(i.at)} {formatTime(i.at)} · {i.reported_by.label}
          {i.bus && ` · ${i.bus.label}`}
          {i.route && ` · ${i.route.label}`}
          {i.photos > 0 && ` · ${i.photos} photo${i.photos > 1 ? "s" : ""}`}
        </span>
      </div>
      <p style={{ margin: "6px 0", whiteSpace: "pre-wrap" }}>{i.description}</p>
      {i.resolution && <p className="mut">Resolution: {i.resolution}</p>}
      {canAct && i.status !== "resolved" && (
        <form
          className="row"
          style={{ gap: 12, flexWrap: "wrap", alignItems: "flex-end" }}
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
          <button className="btn btn-primary" type="submit" disabled={set.isPending}>
            Resolve
          </button>
        </form>
      )}
      {set.error && <p role="alert">{set.error.message}</p>}
    </article>
  );
}
