import { Inbox } from "lucide-react";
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
import { EmptyState, ErrorBanner, LoadingTable, PageHeader } from "../shell/ui";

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
      <PageHeader
        title="Parent requests"
        subtitle="Review stop changes, pickup persons and contact requests from guardians."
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
      {canAct && status === "open" && (
        <ErrorBanner
          tone="info"
          message="Approving tells the parents; it doesn't change the stop or contact. Make that change on the student or guardian yourself."
        />
      )}
      {list.error && <ErrorBanner message={list.error.message} />}
      <section className="card">
        {list.isPending && !list.data ? (
          <LoadingTable rows={4} cols={3} />
        ) : list.data && rows.length === 0 ? (
          <EmptyState
            icon={<Inbox size={22} />}
            title="No requests here"
            description="Parent requests matching this filter will show up here."
          />
        ) : (
          <div className="card-b feed-list">
            {rows.map((r) => (
              <RequestCard key={r.id} request={r} canAct={canAct} />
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

function RequestCard({ request: r, canAct }: { request: SchoolRequest; canAct: boolean }) {
  const decide = useDecideRequest();
  const [reply, setReply] = useState("");
  const [label, cls] = STATUS[r.status];
  const lines = detailLines(r);
  return (
    <article className="feed-item">
      <div className="row" style={{ gap: 8, flexWrap: "wrap" }}>
        <span className="b fs14">{KIND[r.kind]}</span>
        <span className={cls}>{label}</span>
        <span className="sb6">
          {r.student.name}{" "}
          <span className="mut" style={{ fontWeight: 400 }}>
            {r.student.class_name}
            {r.student.section && `-${r.student.section}`}
          </span>
        </span>
      </div>
      <div className="mut fs12 mt4 num">
        {formatDate(r.created_at)} {formatTime(r.created_at)} · from {r.sent_by.name} (
        {r.sent_by.mobile})
      </div>
      {lines.length > 0 && (
        <div className="mt8" style={{ display: "grid", gap: 3, color: "var(--ink-2)" }}>
          {lines.map((l) => (
            <div key={l}>{l}</div>
          ))}
        </div>
      )}
      {r.status !== "open" && (
        <div className="mut fs12 mt8">
          {r.handled_by && `${label} by ${r.handled_by}`}
          {r.handled_at && ` · ${formatDate(r.handled_at)}`}
          {r.response && ` · “${r.response}”`}
        </div>
      )}
      {canAct && r.status === "open" && (
        <div className="inline-form mt12">
          <div style={{ flex: "1 1 240px", minWidth: 0 }}>
            <Field label="Reply to the parent (needed to decline)">
              <input
                className="inp"
                maxLength={300}
                placeholder="Done from Monday"
                value={reply}
                onChange={(e) => setReply(e.target.value)}
              />
            </Field>
          </div>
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
      {decide.error && <ErrorBanner className="mt8" message={decide.error.message} />}
    </article>
  );
}
