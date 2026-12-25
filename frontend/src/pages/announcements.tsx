import { Megaphone } from "lucide-react";
import { useState } from "react";
import { useMe } from "../api/auth";
import { useCampuses } from "../api/campuses";
import { useAnnouncements, useCreateAnnouncement } from "../api/inbox";
import { useRoutes } from "../api/routes";
import { formatDate, formatTime } from "../lib/dates";
import { Field } from "../shell/field";
import { EmptyState, ErrorBanner, LoadingTable, PageHeader } from "../shell/ui";

/** Who may post (human decision 2026-12-17): the owner and admins; a UI hint, the API enforces. */
const POSTERS = new Set(["owner", "admin"]);

/**
 * `/announcements`: messages to parents (docs/05 §4). The owner or an admin posts one to the whole school (all-campus
 * users only), a campus or a route; it is pushed at once to the guardians of the active students it reaches and
 * shows on their app's home until read. A push can't be taken back, so posting asks twice.
 */
export function AnnouncementsPage() {
  const me = useMe();
  const role = me.data?.user?.role ?? "";
  const canPost = POSTERS.has(role) && !me.data?.read_only;
  const list = useAnnouncements();
  const rows = list.data?.pages.flatMap((p) => p.items ?? []) ?? [];
  return (
    <>
      <PageHeader
        title="Announcements"
        subtitle="Send push messages to parents across the school, a campus or a route."
      />
      {canPost && <NewAnnouncementForm allCampus={me.data?.user?.campus_id == null} />}
      {list.error && <ErrorBanner message={list.error.message} />}
      <section className="card">
        <div className="card-h">
          <span className="card-t">Sent announcements</span>
        </div>
        {list.isPending && !list.data ? (
          <LoadingTable rows={3} cols={2} />
        ) : list.data && rows.length === 0 ? (
          <EmptyState
            icon={<Megaphone size={22} />}
            title="No announcements yet"
            description="Messages sent to parents will be listed here."
          />
        ) : (
          <div className="card-b feed-list">
            {rows.map((a) => (
              <article key={a.id} className="feed-item">
                <div className="b fs14">{a.title}</div>
                <div className="mut fs12 mt4 num">
                  {formatDate(a.created_at)} {formatTime(a.created_at)} · {a.created_by.label} · to{" "}
                  {a.route
                    ? `route ${a.route.label}`
                    : a.campus
                      ? a.campus.label
                      : "the whole school"}
                </div>
                <p style={{ margin: "8px 0 0", whiteSpace: "pre-wrap", color: "var(--ink-2)" }}>
                  {a.body}
                </p>
              </article>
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

type Reach = "school" | "campus" | "route";

function NewAnnouncementForm({ allCampus }: { allCampus: boolean }) {
  const create = useCreateAnnouncement();
  const campuses = useCampuses();
  const routes = useRoutes();
  const [reach, setReach] = useState<Reach>(allCampus ? "school" : "campus");
  const [target, setTarget] = useState("");
  const [title, setTitle] = useState("");
  const [body, setBody] = useState("");
  const [confirming, setConfirming] = useState(false);
  const activeCampuses = (campuses.data ?? []).filter((c) => c.is_active);
  const activeRoutes = (routes.data ?? []).filter((r) => r.is_active);
  const ready = title.trim() && body.trim() && (reach === "school" || target);
  const reachText =
    reach === "school"
      ? "every parent in the school"
      : reach === "campus"
        ? `the parents of ${activeCampuses.find((c) => String(c.id) === target)?.name ?? "the campus"}`
        : `the parents on route ${activeRoutes.find((r) => String(r.id) === target)?.code ?? ""}`;

  const send = () => {
    const id = Number(target);
    create.mutate(
      {
        title: title.trim(),
        body: body.trim(),
        ...(reach === "campus" ? { campus_id: id } : {}),
        ...(reach === "route" ? { route_id: id } : {}),
      },
      {
        onSuccess: () => {
          setTitle("");
          setBody("");
          setConfirming(false);
        },
        onError: () => setConfirming(false),
      },
    );
  };

  return (
    <section className="card mb16">
      <div className="card-h">
        <span className="card-t">New announcement</span>
      </div>
      <form
        className="card-b"
        style={{ display: "grid", gap: 12 }}
        onSubmit={(e) => {
          e.preventDefault();
          if (ready) setConfirming(true);
        }}
      >
        <div className="form-grid">
          <Field label="To">
            <select
              className="sel"
              value={reach}
              onChange={(e) => {
                setReach(e.target.value as Reach);
                setTarget("");
                setConfirming(false);
              }}
            >
              {allCampus && <option value="school">Whole school</option>}
              <option value="campus">A campus</option>
              <option value="route">A route</option>
            </select>
          </Field>
          {reach === "campus" && (
            <Field label="Campus">
              <select
                className="sel"
                required
                value={target}
                onChange={(e) => setTarget(e.target.value)}
              >
                <option value="">Pick one</option>
                {activeCampuses.map((c) => (
                  <option key={c.id} value={c.id}>
                    {c.name}
                  </option>
                ))}
              </select>
            </Field>
          )}
          {reach === "route" && (
            <Field label="Route">
              <select
                className="sel"
                required
                value={target}
                onChange={(e) => setTarget(e.target.value)}
              >
                <option value="">Pick one</option>
                {activeRoutes.map((r) => (
                  <option key={r.id} value={r.id}>
                    {r.code} · {r.name}
                  </option>
                ))}
              </select>
            </Field>
          )}
        </div>
        <Field label="Title">
          <input
            className="inp"
            required
            maxLength={80}
            placeholder="Buses 15 minutes late tomorrow"
            value={title}
            onChange={(e) => setTitle(e.target.value)}
          />
        </Field>
        <Field label="Message">
          <textarea
            className="inp"
            required
            maxLength={1000}
            rows={4}
            value={body}
            onChange={(e) => setBody(e.target.value)}
          />
        </Field>
        {confirming ? (
          <div className="alert-box alert-warn" style={{ alignItems: "center", flexWrap: "wrap" }}>
            <span className="sb6" style={{ flex: "1 1 240px" }}>
              Send to {reachText} now? A notification can't be taken back.
            </span>
            <div className="row" style={{ gap: 8 }}>
              <button
                className="btn btn-primary btn-sm"
                type="button"
                disabled={create.isPending}
                onClick={send}
              >
                Send now
              </button>
              <button
                className="btn btn-outline btn-sm"
                type="button"
                onClick={() => setConfirming(false)}
              >
                Back
              </button>
            </div>
          </div>
        ) : (
          <div>
            <button className="btn btn-primary" type="submit" disabled={!ready}>
              Send to parents…
            </button>
          </div>
        )}
        {create.isSuccess && (
          <ErrorBanner tone="ok" message={`Queued for ${create.data.recipients ?? 0} parents.`} />
        )}
        {create.error && <ErrorBanner message={create.error.message} />}
      </form>
    </section>
  );
}
