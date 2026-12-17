import { useState } from "react";
import { useMe } from "../api/auth";
import {
  type RequestStatus,
  type SchoolRequest,
  useDecideRequest,
  useRequests,
} from "../api/inbox";
import { formatDate, formatTime } from "../lib/dates";
import { can } from "../lib/perms";
import { Field } from "../shell/field";

const KIND: Record<SchoolRequest["kind"], string> = {
  stop_change: "Stop change",
  pickup_person: "Pickup person",
  contact: "Contact change",
  other: "Other",
};

const STATUS: Record<SchoolRequest["status"], [string, string]> = {
  open: ["Open", "bd bd-blue"],
  approved: ["Approved", "bd bd-green"],
  rejected: ["Declined", "bd bd-red"],
  closed: ["Closed", "bd bd-gray"],
};

const FILTERS: [RequestStatus, string][] = [
  ["open", "Open"],
  ["handled", "Handled"],
  ["all", "All"],
];

/** The parent's details as lines (docs/04 `POST /parent/requests`, by kind). */
function detailLines(r: SchoolRequest): string[] {
  const d = (r.details ?? {}) as Record<string, unknown>;
  const s = (k: string) => (typeof d[k] === "string" && d[k] ? String(d[k]) : null);
  const out: string[] = [];
  if (s("direction"))
    out.push(d.direction === "to_school" ? "Morning (to school)" : "Afternoon (home)");
  if (typeof d.stop_id === "number") out.push(`New stop #${d.stop_id}`);
  if (s("name")) out.push(`Name: ${s("name")}${s("relation") ? ` (${s("relation")})` : ""}`);
  if (s("mobile")) out.push(`Mobile: ${s("mobile")}`);
  if (s("note")) out.push(`“${s("note")}”`);
  return out;
}

/**
 * `/requests`: parents' requests (docs/05 §8), in my scope. Approve or decline with a reply; the child's guardians
 * get a push. Approving changes nothing by itself: make the change on the student or guardian (human decision
 * 2026-12-17).
 */
export function RequestsPage() {
  const me = useMe();
  const canAct = can(new Set(me.data?.permissions ?? []), "live") && !me.data?.read_only;
  const [status, setStatus] = useState<RequestStatus>("open");
  const list = useRequests(status);
  const rows = list.data?.pages.flatMap((p) => p.items ?? []) ?? [];
  return (
    <>
      <h1 className="fs20 b mb12">Parent requests</h1>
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
      {canAct && status === "open" && (
        <p className="mut fs12 mb12">
          Approving tells the parents; it doesn't change the stop or contact. Make that change on
          the student or guardian yourself.
        </p>
      )}
      {list.error && <p role="alert">{list.error.message}</p>}
      <section className="card">
        <div className="card-b" style={{ display: "grid", gap: 12 }}>
          {list.data && rows.length === 0 && <p className="mut">No requests here.</p>}
          {rows.map((r) => (
            <RequestCard key={r.id} request={r} canAct={canAct} />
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

function RequestCard({ request: r, canAct }: { request: SchoolRequest; canAct: boolean }) {
  const decide = useDecideRequest();
  const [reply, setReply] = useState("");
  const [label, cls] = STATUS[r.status];
  const lines = detailLines(r);
  return (
    <article style={{ borderBottom: "1px solid var(--line, #e5e7eb)", paddingBottom: 12 }}>
      <div className="row" style={{ gap: 8, alignItems: "center", flexWrap: "wrap" }}>
        <span className="b">{KIND[r.kind]}</span>
        <span className={cls}>{label}</span>
        <span>
          {r.student.name}{" "}
          <span className="mut">
            {r.student.class_name}
            {r.student.section && `-${r.student.section}`}
          </span>
        </span>
      </div>
      <div className="mut fs12">
        {formatDate(r.created_at)} {formatTime(r.created_at)} · from {r.sent_by.name} (
        {r.sent_by.mobile})
      </div>
      {lines.map((l) => (
        <div key={l}>{l}</div>
      ))}
      {r.status !== "open" && (
        <div className="mut fs12" style={{ marginTop: 4 }}>
          {r.handled_by && `${label} by ${r.handled_by}`}
          {r.handled_at && ` · ${formatDate(r.handled_at)}`}
          {r.response && ` · “${r.response}”`}
        </div>
      )}
      {canAct && r.status === "open" && (
        <div className="row mt12" style={{ gap: 12, flexWrap: "wrap", alignItems: "flex-end" }}>
          <Field label="Reply to the parent (needed to decline)">
            <input
              className="inp"
              maxLength={300}
              placeholder="Done from Monday"
              value={reply}
              onChange={(e) => setReply(e.target.value)}
            />
          </Field>
          <button
            className="btn btn-primary"
            type="button"
            disabled={decide.isPending}
            onClick={() => decide.mutate({ id: r.id, decision: "approve", response: reply.trim() })}
          >
            Approve
          </button>
          <button
            className="btn btn-outline"
            type="button"
            disabled={decide.isPending || !reply.trim()}
            onClick={() => decide.mutate({ id: r.id, decision: "reject", response: reply.trim() })}
          >
            Decline
          </button>
        </div>
      )}
      {decide.error && <p role="alert">{decide.error.message}</p>}
    </article>
  );
}
