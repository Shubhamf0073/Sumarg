import { useMutation, useQueryClient } from "@tanstack/react-query";
import { Plus, Route as RouteIcon } from "lucide-react";
import { useState } from "react";
import { SignedOut, useMe } from "../api/auth";
import { api } from "../api/client";
import { useRoutes } from "../api/routes";
import {
  type ScanList,
  type Trip,
  TripRunning,
  useAddTrip,
  useCancelTrip,
  useEndTrip,
  useStartTrip,
  useTripScans,
  useTrips,
} from "../api/trips";
import { formatDate, formatTime, todayIST } from "../lib/dates";
import { can } from "../lib/perms";
import { useVocab, type Vocab } from "../lib/vocab";
import { Field } from "../shell/field";
import { InspectorKV, InspectorSection, SplitWorkspace, useInspector } from "../shell/inspector";
import { EmptyState, ErrorBanner, LoadingTable, PageHeader, TableWrap } from "../shell/ui";

const STATUS: Record<Trip["status"], [string, string]> = {
  scheduled: ["Scheduled", "bd bd-blue"],
  started: ["Running", "bd bd-green"],
  completed: ["Done", "bd bd-gray"],
  cancelled: ["Cancelled", "bd bd-red"],
};

const SHIFT: Record<Trip["route"]["shift"], string> = {
  regular: "",
  half_day: "Half day",
  activity: "Activity",
};

const SCAN_WHY: Record<ScanList["why"], string> = {
  arrived: "Arrived with",
  camp: "Campus boarding",
  dep: "Leaving campus",
};

type StatusFilter = "all" | Trip["status"];

function useInspectionOverride() {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: async ({
      id,
      version,
      reason,
    }: {
      id: number;
      version: number;
      reason: string;
    }) => {
      const { data, error, response } = await api.POST(
        "/api/school/trips/{id}/inspection-override",
        {
          params: { path: { id } },
          body: { version, reason },
        },
      );
      if (response.status === 401) throw new SignedOut();
      if (error || !data) throw new Error(error?.message ?? "Could not override the inspection.");
      return data;
    },
    onSettled: () => qc.invalidateQueries({ queryKey: ["school", "trips"] }),
  });
}

/**
 * `/trips`: 62% / 38% Master-Detail trip schedule workspace (M8R.35, ADR A41).
 * Clicking any row opens the sticky Trip Inspector (`overview`, `scans`, `actions`) without
 * losing scroll position, day filter, or status filter.
 */
export function TripsPage() {
  const me = useMe();
  const v = useVocab();
  const perms = new Set(me.data?.permissions ?? []);
  const canEdit = can(perms, "transport") && !me.data?.read_only;
  const [date, setDate] = useState(todayIST());
  const [statusFilter, setStatusFilter] = useState<StatusFilter>("all");
  const [showAdd, setShowAdd] = useState(false);

  const trips = useTrips(date);
  const inspector = useInspector(["overview", "scans", "actions"] as const);
  const inspectorOpen = inspector.inspectId != null;

  const allRows = [...(trips.data ?? [])].sort(
    (a, b) =>
      a.route.planned_start.localeCompare(b.route.planned_start) ||
      a.route.code.localeCompare(b.route.code),
  );
  const rows =
    statusFilter === "all" ? allRows : allRows.filter((t) => t.status === statusFilter);
  const inspected =
    inspector.inspectId != null
      ? (allRows.find((t) => t.id === inspector.inspectId) ?? null)
      : null;

  return (
    <>
      <PageHeader
        title="Trips"
        subtitle="Daily trip schedule, cabin scans and manual start/end controls."
        actions={
          canEdit ? (
            <button
              className={showAdd ? "btn btn-outline" : "btn btn-primary"}
              type="button"
              aria-expanded={showAdd}
              onClick={() => setShowAdd((s) => !s)}
            >
              <Plus size={15} aria-hidden="true" />
              {showAdd ? "Close form" : "Add trip"}
            </button>
          ) : undefined
        }
      />

      <div className="filter-bar">
        <Field label="Day">
          <input
            className="inp"
            type="date"
            value={date}
            onChange={(e) => e.target.value && setDate(e.target.value)}
          />
        </Field>
        <button className="btn btn-outline" type="button" onClick={() => setDate(todayIST())}>
          Today
        </button>
      </div>

      {canEdit && showAdd && <AddTrip date={date} v={v} />}
      {trips.error && <ErrorBanner message={trips.error.message} />}

      <SplitWorkspace
        open={inspectorOpen}
        onClose={inspector.closeInspector}
        ariaLabel="Trip inspector"
        title={
          inspected
            ? `${inspected.route.code} · ${inspected.route.name}`
            : inspector.inspectId != null
              ? `Trip #${inspector.inspectId}`
              : undefined
        }
        subtitle={
          inspected
            ? `${inspected.vehicle.label} · ${inspected.route.planned_start} IST`
            : undefined
        }
        badge={
          inspected ? (
            <span className={STATUS[inspected.status][1]}>{STATUS[inspected.status][0]}</span>
          ) : undefined
        }
        tabs={[
          { key: "overview", label: "Overview" },
          { key: "scans", label: "Scans" },
          { key: "actions", label: "Actions" },
        ]}
        activeTab={inspector.activeTab}
        onTabChange={inspector.setTab}
        inspector={
          inspected ? (
            <TripInspectorBody
              key={inspected.id}
              trip={inspected}
              activeTab={inspector.activeTab}
              canEdit={canEdit}
            />
          ) : (
            <InspectorSection title="Trip details">
              <p className="mut fs13">
                This trip is not in the selected day ({formatDate(date)}). Pick its service date to
                inspect and manage it.
              </p>
            </InspectorSection>
          )
        }
      >
        <section className="card">
          <div className="card-h" style={{ flexWrap: "wrap", gap: 8 }}>
            <span className="card-t num">
              {rows.length} {rows.length === 1 ? "trip" : "trips"}
              {statusFilter !== "all" ? ` of ${allRows.length}` : ""}
            </span>
            <div
              className="status-pills"
              style={{ margin: 0 }}
              role="group"
              aria-label="Filter trips by status"
            >
              {(
                [
                  ["all", "All"],
                  ["started", "Running"],
                  ["scheduled", "Scheduled"],
                  ["completed", "Done"],
                  ["cancelled", "Cancelled"],
                ] as const
              ).map(([key, label]) => (
                <button
                  key={key}
                  type="button"
                  className={
                    statusFilter === key ? "btn btn-sm btn-soft" : "btn btn-sm btn-outline"
                  }
                  aria-pressed={statusFilter === key}
                  onClick={() => setStatusFilter(key)}
                >
                  {label}
                </button>
              ))}
            </div>
          </div>

          {trips.isPending && !trips.data ? (
            <LoadingTable rows={5} cols={5} />
          ) : trips.data && rows.length === 0 ? (
            <EmptyState
              icon={<RouteIcon size={22} />}
              title={allRows.length === 0 ? "No trips this day" : "No matching trips"}
              description={
                allRows.length === 0
                  ? `Regular routes schedule automatically on ${v.destLower} days at 00:30.`
                  : "Switch back to All to see every trip on this day."
              }
            />
          ) : (
            <TableWrap>
              <table className="tbl">
                <thead>
                  <tr>
                    <th>Start</th>
                    <th>Route</th>
                    <th>Bus</th>
                    <th>Driver</th>
                    <th>Status</th>
                  </tr>
                </thead>
                <tbody>
                  {rows.map((t) => {
                    const dir =
                      t.route.direction === "to_school"
                        ? v.toDest.toLowerCase()
                        : v.fromDest.toLowerCase();
                    const [label, cls] = STATUS[t.status];
                    const selected = t.id === inspector.inspectId;
                    return (
                      <tr
                        key={t.id}
                        className={selected ? "tr-selectable tr-selected" : "tr-selectable"}
                        tabIndex={0}
                        aria-selected={selected}
                        onClick={() => inspector.openInspector(t.id)}
                        onKeyDown={(e) => {
                          if (e.target !== e.currentTarget) return;
                          if (e.key === "Enter" || e.key === " ") {
                            e.preventDefault();
                            inspector.openInspector(t.id);
                          }
                        }}
                      >
                        <td className="b num nowrap">{t.route.planned_start}</td>
                        <td>
                          <span className="b">{t.route.code}</span> {t.route.name}{" "}
                          <span className="mut fs12">
                            {dir}
                            {SHIFT[t.route.shift] && ` · ${SHIFT[t.route.shift]}`}
                          </span>
                        </td>
                        <td className="nowrap">
                          {t.vehicle.label}{" "}
                          <span className="mut fs12 m5 num">{t.vehicle.reg_no}</span>
                        </td>
                        <td>{t.driver?.name ?? <span className="mut">—</span>}</td>
                        <td>
                          <div className="row" style={{ gap: 6, flexWrap: "wrap" }}>
                            <span className={cls}>{label}</span>
                            {t.inspection_ok === false && !t.inspection_override_at && (
                              <span className="bd bd-red">Inspection failed</span>
                            )}
                            {t.cancel_reason && (
                              <span className="mut fs12">{t.cancel_reason}</span>
                            )}
                          </div>
                        </td>
                      </tr>
                    );
                  })}
                </tbody>
              </table>
            </TableWrap>
          )}
        </section>
      </SplitWorkspace>
    </>
  );
}

function TripInspectorBody(props: {
  trip: Trip;
  activeTab: "overview" | "scans" | "actions";
  canEdit: boolean;
}) {
  const v = useVocab();
  const t = props.trip;

  if (props.activeTab === "scans") {
    return (
      <InspectorSection title="Cabin scans">
        {t.started_at ? (
          <CabinScans trip={t} />
        ) : (
          <p className="mut fs13">Cabin scans appear once the trip starts.</p>
        )}
      </InspectorSection>
    );
  }

  if (props.activeTab === "actions") {
    return <TripActions trip={t} canEdit={props.canEdit} />;
  }

  const dir = t.route.direction === "to_school" ? v.toDest : v.fromDest;
  const shiftText = SHIFT[t.route.shift] || "Regular";
  return (
    <>
      <InspectorSection title="Schedule & run">
        <InspectorKV
          items={[
            { label: "Route", value: `${t.route.code} · ${t.route.name}` },
            { label: "Direction", value: dir },
            { label: "Shift", value: shiftText },
            { label: "Service date", value: formatDate(t.service_date), mono: true },
            { label: "Planned start", value: `${t.route.planned_start} IST`, mono: true },
            {
              label: "Started",
              value: t.started_at
                ? `${formatTime(t.started_at)}${t.started_by ? ` (${t.started_by.replace("_", " ")})` : ""}`
                : "—",
              mono: Boolean(t.started_at),
            },
            {
              label: "Ended",
              value: t.ended_at
                ? `${formatTime(t.ended_at)}${t.ended_by ? ` (${t.ended_by.replace("_", " ")})` : ""}`
                : "—",
              mono: Boolean(t.ended_at),
            },
            {
              label: "Distance",
              value: t.distance_m != null ? `${(t.distance_m / 1000).toFixed(1)} km` : "—",
              mono: true,
            },
          ]}
        />
      </InspectorSection>

      <InspectorSection title="Bus, crew & unit">
        <InspectorKV
          items={[
            { label: "Bus", value: `${t.vehicle.label} (${t.vehicle.reg_no})`, mono: true },
            { label: "Driver", value: t.driver?.name ?? "—" },
            { label: "Attendant", value: t.attendant?.name ?? "—" },
            { label: "Unit UID", value: t.unit_uid ?? "None on the bus", mono: true },
          ]}
        />
      </InspectorSection>

      {(t.inspection_ok != null || t.inspection_override_at || t.cancel_reason) && (
        <InspectorSection title="Checks & notes">
          <InspectorKV
            items={[
              {
                label: "Inspection",
                value:
                  t.inspection_ok == null ? (
                    "—"
                  ) : (
                    <span className={t.inspection_ok ? "bd bd-green" : "bd bd-red"}>
                      {t.inspection_ok ? "Passed" : "Failed"}
                    </span>
                  ),
              },
              ...(t.inspection_override_at
                ? [
                    {
                      label: "Override",
                      value: `${formatTime(t.inspection_override_at)}${t.inspection_override_reason ? ` · ${t.inspection_override_reason}` : ""}`,
                    },
                  ]
                : []),
              ...(t.cancel_reason ? [{ label: "Cancel reason", value: t.cancel_reason }] : []),
            ]}
          />
        </InspectorSection>
      )}
    </>
  );
}

function TripActions({ trip: t, canEdit }: { trip: Trip; canEdit: boolean }) {
  const cancel = useCancelTrip();
  const override = useInspectionOverride();
  const [reason, setReason] = useState("");
  const [replaced, setReplaced] = useState(false);
  const [overrideReason, setOverrideReason] = useState("");

  if (!canEdit) {
    return (
      <InspectorSection title="Actions">
        <p className="mut fs13">Your account has read-only access to trips.</p>
      </InspectorSection>
    );
  }

  const needsOverride =
    t.status === "scheduled" && t.inspection_ok === false && !t.inspection_override_at;

  return (
    <>
      {(t.status === "scheduled" && t.service_date === todayIST()) || t.status === "started" ? (
        <InspectorSection title="Start / end trip">
          <StartEnd trip={t} />
        </InspectorSection>
      ) : null}

      {needsOverride && (
        <InspectorSection title="Inspection override">
          <p className="mut fs12 mb8">
            The latest safety inspection failed. Record a reason to allow starting this trip.
          </p>
          <form
            style={{ display: "grid", gap: 10 }}
            onSubmit={(e) => {
              e.preventDefault();
              override.mutate(
                { id: t.id, version: t.version, reason: overrideReason },
                { onSuccess: () => setOverrideReason("") },
              );
            }}
          >
            <Field label="Override reason">
              <input
                className="inp"
                required
                maxLength={200}
                placeholder="Checked by mechanic; safe to run"
                value={overrideReason}
                onChange={(e) => setOverrideReason(e.target.value)}
              />
            </Field>
            <button className="btn btn-outline" type="submit" disabled={override.isPending}>
              Allow start (override)
            </button>
          </form>
          {override.error && <ErrorBanner className="mt8" message={override.error.message} />}
        </InspectorSection>
      )}

      {t.status === "scheduled" && (
        <InspectorSection title="Cancel trip">
          <form
            style={{ display: "grid", gap: 10 }}
            onSubmit={(e) => {
              e.preventDefault();
              cancel.mutate(
                { id: t.id, version: t.version, reason, replaced },
                { onSuccess: () => setReason("") },
              );
            }}
          >
            <Field label="Reason">
              <input
                className="inp"
                required
                maxLength={200}
                placeholder="Bus breakdown"
                value={reason}
                onChange={(e) => setReason(e.target.value)}
              />
            </Field>
            <label className="chkrow">
              <input
                type="checkbox"
                checked={replaced}
                onChange={(e) => setReplaced(e.target.checked)}
              />
              <span>Replaced by a half-day or activity bus: don't alert parents</span>
            </label>
            <div>
              <button className="btn btn-outline" type="submit" disabled={cancel.isPending}>
                Cancel trip
              </button>
            </div>
          </form>
          <p className="mut fs12 mt8">
            Unless ticked, parents of this route's children get a "bus not running" notice once app
            notifications are switched on; until then, phone them. Ticked: share the replacement bus
            and time directly.
          </p>
          {cancel.error && <ErrorBanner className="mt8" message={cancel.error.message} />}
        </InspectorSection>
      )}

      {t.status === "cancelled" && (
        <InspectorSection title="Restore trip">
          <p className="mut fs13">
            Use Add trip for this same route and service date to bring this cancelled trip back.
          </p>
        </InspectorSection>
      )}

      {t.status === "completed" && (
        <InspectorSection title="Actions">
          <p className="mut fs13">This trip has ended and cannot be restarted.</p>
        </InspectorSection>
      )}
    </>
  );
}

/**
 * A Rev R trip's cabin scans (docs/05 §3): who each scan read and which of the route's students it
 * didn't. A partial scan lists only the cards new on it, so "not read" isn't shown for it.
 */
function CabinScans({ trip: t }: { trip: Trip }) {
  const q = useTripScans(t.id, true);
  if (q.isPending) return <div className="mut fs12">Loading cabin scans…</div>;
  if (q.error) return <ErrorBanner message={q.error.message} />;
  const scans = [...(q.data.departure ?? []), ...(q.data.arrived ? [q.data.arrived] : [])];
  const route = q.data.route_students ?? [];
  const notBoarded = q.data.not_boarded ?? [];
  if (scans.length === 0 && notBoarded.length === 0) {
    return t.unit_uid ? (
      <div className="mut fs12">No cabin scans kept for this trip.</div>
    ) : (
      <div className="mut fs12">No boarding unit is installed on this bus.</div>
    );
  }
  return (
    <div style={{ display: "grid", gap: 12 }}>
      {scans.map((s) => {
        const found = s.students ?? [];
        const read = new Set(found.map((x) => x.id));
        const missing = route.filter((x) => !read.has(x.id));
        return (
          <div
            key={`${s.why}-${s.at}`}
            style={{ borderBottom: "1px solid var(--line)", paddingBottom: 10 }}
          >
            <div className="row" style={{ justifyContent: "space-between", gap: 8 }}>
              <span className="sb6 fs13">{SCAN_WHY[s.why]}</span>
              <span className="mut fs12 num">
                {formatTime(s.at)} · {found.length} read
                {s.unknown_cards > 0 && ` · ${s.unknown_cards} unknown`}
                {!s.known && " · partial"}
              </span>
            </div>
            <div className="fs12 mt4">
              {found.map((x) => x.name + (x.on_route ? "" : " (other route)")).join(", ") || "—"}
            </div>
            {s.known && missing.length > 0 && (
              <div className="fs12 mut mt4">Not read: {missing.map((x) => x.name).join(", ")}</div>
            )}
          </div>
        );
      })}
      {notBoarded.length > 0 && (
        <div style={{ display: "grid", gap: 6 }}>
          <div className="sb6 fs13">Not on the bus</div>
          {notBoarded.map((nb) => (
            <div
              key={`${nb.student_id}-${nb.at}`}
              className="row fs12"
              style={{ gap: 8, flexWrap: "wrap" }}
            >
              <span>{nb.student_name}</span>
              <span className="mut num">{formatTime(nb.at)}</span>
              {nb.cleared_at && (
                <span className="bd bd-green">
                  Found on {nb.cleared_bus_label ?? "another bus"} · {formatTime(nb.cleared_at)}
                </span>
              )}
            </div>
          ))}
        </div>
      )}
    </div>
  );
}

function AddTrip({ date, v }: { date: string; v: Vocab }) {
  const routes = useRoutes();
  const add = useAddTrip();
  const [route, setRoute] = useState("");
  const [note, setNote] = useState("");
  const usable = (routes.data ?? [])
    .filter((r) => r.is_active && r.vehicle_id != null)
    .sort(
      (a, b) =>
        (a.shift === "regular" ? 1 : 0) - (b.shift === "regular" ? 1 : 0) ||
        a.code.localeCompare(b.code),
    );

  return (
    <section className="card mb16">
      <div className="card-h">
        <span className="card-t">Add a trip for this day</span>
      </div>
      <div className="card-b">
        <form
          className="inline-form"
          onSubmit={(e) => {
            e.preventDefault();
            setNote("");
            add.mutate(
              { route_id: Number(route), service_date: date },
              {
                onSuccess: (r) => {
                  setRoute("");
                  setNote(r.restored ? "The cancelled trip is back on." : "Trip added.");
                },
              },
            );
          }}
        >
          <div style={{ flex: "1 1 260px", minWidth: 0 }}>
            <Field label="Route">
              <select
                className="sel"
                required
                value={route}
                onChange={(e) => setRoute(e.target.value)}
              >
                <option value="">Choose a route</option>
                {usable.map((r) => (
                  <option key={r.id} value={r.id}>
                    {r.code} {r.name} (
                    {r.direction === "to_school" ? v.toDest.toLowerCase() : v.fromDest.toLowerCase()}
                    {r.shift !== "regular" && `, ${SHIFT[r.shift].toLowerCase()}`})
                  </option>
                ))}
              </select>
            </Field>
          </div>
          <button className="btn btn-primary" type="submit" disabled={add.isPending || !route}>
            Add trip
          </button>
        </form>
        {add.error && <ErrorBanner className="mt8" message={add.error.message} />}
        {note && <ErrorBanner className="mt8" tone="ok" message={note} />}
        <p className="mut fs12 mt8">
          For a half day or an activity, today up to 30 days ahead. The trip takes the route's bus
          and crew as they are now; regular routes get their trips at 00:30 on {v.destLower} days.
        </p>
      </div>
    </section>
  );
}

/** Start today's scheduled trip or end a running one from the portal (M8R.16). */
function StartEnd({ trip: t }: { trip: Trip }) {
  const start = useStartTrip();
  const end = useEndTrip();
  const running = start.error instanceof TripRunning;
  const [sure, setSure] = useState(false);

  if (t.status === "scheduled" && t.service_date === todayIST()) {
    return (
      <div style={{ display: "grid", gap: 6 }}>
        <div className="row" style={{ gap: 12, flexWrap: "wrap" }}>
          <button
            className="btn btn-primary"
            type="button"
            disabled={start.isPending}
            onClick={() => start.mutate({ id: t.id, version: t.version, endRunning: running })}
          >
            {running ? "Start anyway" : "Start trip now"}
          </button>
          <span className="mut fs12">
            Parents are told the bus has started, as when the driver starts it in the app.
          </span>
        </div>
        {start.error && <ErrorBanner message={start.error.message} />}
      </div>
    );
  }
  if (t.status === "started") {
    return (
      <div style={{ display: "grid", gap: 6 }}>
        <div className="row" style={{ gap: 10, flexWrap: "wrap" }}>
          <button
            className={sure ? "btn btn-danger" : "btn btn-outline"}
            type="button"
            disabled={end.isPending}
            onClick={() => (sure ? end.mutate({ id: t.id, version: t.version }) : setSure(true))}
          >
            {sure ? "Yes, end it" : "End trip now"}
          </button>
          {sure && (
            <button className="btn btn-outline" type="button" onClick={() => setSure(false)}>
              Cancel
            </button>
          )}
          {sure && (
            <span className="mut fs12">
              The trip can't be restarted, and the bus's unit is told it ended.
            </span>
          )}
        </div>
        {end.error && <ErrorBanner message={end.error.message} />}
      </div>
    );
  }
  return null;
}
