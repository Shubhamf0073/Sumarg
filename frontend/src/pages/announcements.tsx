import { useState } from "react";
import { useMe } from "../api/auth";
import { useCampuses } from "../api/campuses";
import { useAnnouncements, useCreateAnnouncement } from "../api/inbox";
import { useRoutes } from "../api/routes";
import { formatDate, formatTime } from "../lib/dates";
import { Field } from "../shell/field";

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
      <h1 className="fs20 b mb12">Announcements</h1>
      {canPost && <NewAnnouncementForm allCampus={me.data?.user?.campus_id == null} />}
      {list.error && <p role="alert">{list.error.message}</p>}
      <section className="card">
        <div className="card-b" style={{ display: "grid", gap: 12 }}>
          {list.data && rows.length === 0 && <p className="mut">No announcements yet.</p>}
          {rows.map((a) => (
            <article
              key={a.id}
              style={{ borderBottom: "1px solid var(--line, #e5e7eb)", paddingBottom: 12 }}
            >
              <div className="b">{a.title}</div>
              <div className="mut fs12">
                {formatDate(a.created_at)} {formatTime(a.created_at)} · {a.created_by.label} · to{" "}
                {a.route
                  ? `route ${a.route.label}`
                  : a.campus
                    ? a.campus.label
                    : "the whole school"}
              </div>
              <p style={{ margin: "6px 0 0", whiteSpace: "pre-wrap" }}>{a.body}</p>
            </article>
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
    <section className="card mb12">
      <div className="card-h">
        <span className="card-t">New announcement</span>
      </div>
      <form
        className="card-b"
        style={{ display: "grid", gap: 10 }}
        onSubmit={(e) => {
          e.preventDefault();
          if (ready) setConfirming(true);
        }}
      >
        <div className="row" style={{ gap: 12, flexWrap: "wrap", alignItems: "flex-end" }}>
          <Field label="To">
            <select
              className="inp"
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
                className="inp"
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
                className="inp"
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
          <div className="row" style={{ gap: 12, alignItems: "center", flexWrap: "wrap" }}>
            <span className="b">Send to {reachText} now? A notification can't be taken back.</span>
            <button
              className="btn btn-primary"
              type="button"
              disabled={create.isPending}
              onClick={send}
            >
              Send now
            </button>
            <button className="btn btn-outline" type="button" onClick={() => setConfirming(false)}>
              Back
            </button>
          </div>
        ) : (
          <div>
            <button className="btn btn-primary" type="submit" disabled={!ready}>
              Send to parents…
            </button>
          </div>
        )}
        {create.isSuccess && (
          <p className="mut fs12">Queued for {create.data.recipients ?? 0} parents.</p>
        )}
        {create.error && <p role="alert">{create.error.message}</p>}
      </form>
    </section>
  );
}
