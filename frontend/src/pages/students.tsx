import { Plus, UsersRound } from "lucide-react";
import { useState } from "react";
import { useMe } from "../api/auth";
import { useCampuses } from "../api/campuses";
import { useExportStudent } from "../api/reports";
import { useRouteStops, useRoutes } from "../api/routes";
import {
  type Student,
  StudentConflictError,
  type StudentFields,
  type StudentFilter,
  useCreateStudent,
  useStudent,
  useStudents,
  useUpdateStudent,
} from "../api/students";
import { formatDate } from "../lib/dates";
import { can } from "../lib/perms";
import { useVocab } from "../lib/vocab";
import { Field } from "../shell/field";
import {
  InspectorKV,
  InspectorSection,
  type InspectorTabDef,
  SplitWorkspace,
  useInspector,
} from "../shell/inspector";
import { EmptyState, ErrorBanner, LoadingTable, PageHeader, TableWrap } from "../shell/ui";
import { StudentGuardiansForm } from "./guardians";
import { StudentCardForm } from "./student-card";

type Direction = "to_school" | "from_school";

const INSPECTOR_TABS = ["profile", "guardians", "card"] as const;
type StudentTab = (typeof INSPECTOR_TABS)[number];

const MOBILE = /^[6-9][0-9]{9}$/;
const LANGUAGES = [
  ["en", "English"],
  ["gu", "Gujarati"],
  ["hi", "Hindi"],
] as const;

const LANGUAGE_LABELS: Record<string, string> = {
  en: "English",
  gu: "Gujarati",
  hi: "Hindi",
};

/** `/students`: the school's students and their stops. `transport` adds and edits (docs/05 §2). */
export function StudentsPage() {
  const me = useMe();
  const v = useVocab();
  const campuses = useCampuses();
  const routes = useRoutes();
  const [filter, setFilter] = useState<StudentFilter>({ q: "", status: "active" });
  const students = useStudents(filter);
  const [adding, setAdding] = useState(false);
  const { inspectId, activeTab, openInspector, setTab, closeInspector } = useInspector(
    INSPECTOR_TABS,
    "profile",
  );
  const perms = new Set(me.data?.permissions ?? []);
  const canEdit = can(perms, "transport") && !me.data?.read_only;
  // A parent's request for their child's records (docs/07 §3): `reports`, audited by the API.
  const canExport = can(perms, "reports") && !me.data?.read_only;
  const campusName = new Map((campuses.data ?? []).map((c) => [c.id, c.code]));
  const campusLabel = new Map((campuses.data ?? []).map((c) => [c.id, `${c.code} · ${c.name}`]));
  const routeCode = new Map((routes.data ?? []).map((r) => [r.id, r.code]));
  const rows = students.data?.pages.flatMap((p) => p.items) ?? [];
  const listedSelected = inspectId != null ? (rows.find((s) => s.id === inspectId) ?? null) : null;
  const effectiveTab: StudentTab = !canEdit && activeTab !== "profile" ? "profile" : activeTab;

  const inspectorTabs: InspectorTabDef<StudentTab>[] = [
    { key: "profile", label: "Profile" },
    ...(canEdit
      ? ([
          { key: "guardians", label: "Guardians" },
          { key: "card", label: "Card" },
        ] as const)
      : []),
  ];

  const idSearchTerm = v.kind === "trust" ? "enrollment / ID no." : v.idLabel.toLowerCase();
  const emptyIdTerm =
    v.kind === "school"
      ? "admission number"
      : v.kind === "university"
        ? "enrollment number"
        : "ID number";

  return (
    <>
      <PageHeader
        title="Students"
        subtitle="Manage student profiles, route stops, guardians and RFID cards."
        actions={
          canEdit &&
          !adding && (
            <button className="btn btn-primary" type="button" onClick={() => setAdding(true)}>
              <Plus size={16} aria-hidden="true" />
              Add student
            </button>
          )
        }
      />
      {adding && (
        <StudentForm
          key="new"
          student={null}
          onDone={() => setAdding(false)}
          onSaved={(created) => {
            setAdding(false);
            openInspector(created.id, "profile");
          }}
        />
      )}
      <div className="filter-bar">
        <div className="filter-bar-search">
          <input
            className="inp"
            type="search"
            placeholder={`Search name or ${idSearchTerm}`}
            aria-label={`Search name or ${idSearchTerm}`}
            maxLength={60}
            value={filter.q}
            onChange={(e) => setFilter({ ...filter, q: e.target.value })}
          />
        </div>
        <select
          className="sel"
          aria-label="Status filter"
          style={{ width: "auto", minWidth: 140 }}
          value={filter.status}
          onChange={(e) =>
            setFilter({ ...filter, status: e.target.value as StudentFilter["status"] })
          }
        >
          <option value="active">Active</option>
          <option value="left">Left</option>
          <option value="">All</option>
        </select>
      </div>
      {students.error && <ErrorBanner message={students.error.message} />}
      <SplitWorkspace
        open={inspectId != null}
        onClose={closeInspector}
        title={listedSelected ? listedSelected.name : "Student"}
        subtitle={
          listedSelected ? (
            <>
              <span className="num">{listedSelected.admission_no}</span> ·{" "}
              {listedSelected.class_name}
              {listedSelected.section ? ` ${listedSelected.section}` : ""}
            </>
          ) : undefined
        }
        badge={
          listedSelected ? (
            listedSelected.status === "active" ? (
              <span className="bd bd-green">active</span>
            ) : (
              <span className="bd bd-gray">left</span>
            )
          ) : undefined
        }
        tabs={inspectorTabs}
        activeTab={effectiveTab}
        onTabChange={setTab}
        inspector={
          inspectId != null ? (
            <StudentInspectorBody
              key={inspectId}
              studentId={inspectId}
              fallback={listedSelected}
              tab={effectiveTab}
              canEdit={canEdit}
              canExport={canExport}
              campusLabel={campusLabel}
              routeCode={routeCode}
              onTabChange={setTab}
            />
          ) : null
        }
        ariaLabel="Student inspector"
      >
        <section className="card">
          {students.isPending && !students.data ? (
            <LoadingTable rows={6} cols={7} />
          ) : students.data && rows.length === 0 ? (
            <EmptyState
              icon={<UsersRound size={22} />}
              title={filter.q.trim() ? "No matching students" : "No students yet"}
              description={
                filter.q.trim()
                  ? `Try a different name, ${emptyIdTerm} or status filter.`
                  : "Add a student to assign routes, guardians and RFID cards."
              }
            />
          ) : (
            <TableWrap>
              <table className="tbl">
                <thead>
                  <tr>
                    <th>{v.idLabel}</th>
                    <th>Name</th>
                    <th>{v.classCol}</th>
                    <th>Campus</th>
                    <th>Morning</th>
                    <th>Afternoon</th>
                    <th>Status</th>
                    {canEdit && <th />}
                  </tr>
                </thead>
                <tbody>
                  {rows.map((s) => {
                    const isSelected = inspectId === s.id;
                    return (
                      <tr
                        key={s.id}
                        className={isSelected ? "tr-selectable tr-selected" : "tr-selectable"}
                        aria-current={isSelected ? "true" : undefined}
                        tabIndex={0}
                        onClick={() => openInspector(s.id)}
                        onKeyDown={(e) => {
                          if (e.target !== e.currentTarget) return;
                          if (e.key === "Enter" || e.key === " ") {
                            e.preventDefault();
                            openInspector(s.id);
                          }
                        }}
                      >
                        <td className="b m5 num nowrap">{s.admission_no}</td>
                        <td>
                          <div
                            className="row"
                            style={{ gap: 6, flexWrap: "wrap", alignItems: "center" }}
                          >
                            <span className="sb6">{s.name}</span>
                            {s.app_access && (
                              <span
                                className="bd bd-teal"
                                title={
                                  s.mobile
                                    ? `Student app login: ${s.mobile} (${(s.language ?? "en").toUpperCase()})`
                                    : "Student app login enabled"
                                }
                              >
                                App
                              </span>
                            )}
                          </div>
                          {s.special_needs_note && (
                            <div className="mut fs12">{s.special_needs_note}</div>
                          )}
                        </td>
                        <td className="nowrap">
                          {s.class_name}
                          {s.section && ` ${s.section}`}
                        </td>
                        <td>{campusName.get(s.campus_id) ?? "—"}</td>
                        <td className="nowrap">
                          {s.transport ? (
                            (routeCode.get(s.to_route_id ?? 0) ?? "—")
                          ) : (
                            <span className="mut">no transport</span>
                          )}
                        </td>
                        <td className="nowrap">
                          {s.transport ? (routeCode.get(s.from_route_id ?? 0) ?? "—") : ""}
                        </td>
                        <td>
                          {s.status === "active" ? (
                            <span className="bd bd-green">active</span>
                          ) : (
                            <span className="bd bd-gray num">
                              left{s.left_on ? ` ${formatDate(s.left_on)}` : ""}
                            </span>
                          )}
                        </td>
                        {canEdit && (
                          <td>
                            <div
                              className="row nowrap"
                              style={{ gap: 6, justifyContent: "flex-end" }}
                            >
                              <button
                                className="btn btn-sm btn-outline"
                                type="button"
                                onClick={(e) => {
                                  e.stopPropagation();
                                  openInspector(s.id, "guardians");
                                }}
                              >
                                Guardians
                              </button>
                              <button
                                className="btn btn-sm btn-outline"
                                type="button"
                                onClick={(e) => {
                                  e.stopPropagation();
                                  openInspector(s.id, "card");
                                }}
                              >
                                Card
                              </button>
                            </div>
                          </td>
                        )}
                      </tr>
                    );
                  })}
                </tbody>
              </table>
            </TableWrap>
          )}
          {students.hasNextPage && (
            <div className="card-b" style={{ borderTop: "1px solid var(--line)" }}>
              <button
                className="btn btn-outline"
                type="button"
                disabled={students.isFetchingNextPage}
                onClick={() => void students.fetchNextPage()}
              >
                Load more
              </button>
            </div>
          )}
        </section>
      </SplitWorkspace>
    </>
  );
}

function StudentInspectorBody({
  studentId,
  fallback,
  tab,
  canEdit,
  canExport,
  campusLabel,
  routeCode,
  onTabChange,
}: {
  studentId: number;
  fallback: Student | null;
  tab: StudentTab;
  canEdit: boolean;
  canExport: boolean;
  campusLabel: Map<number, string>;
  routeCode: Map<number, string>;
  onTabChange: (tab: StudentTab) => void;
}) {
  const v = useVocab();
  const detail = useStudent(studentId);
  const exportData = useExportStudent();
  const [editing, setEditing] = useState(false);

  const student = detail.data ?? fallback;
  const title = student ? `${student.name} (${student.admission_no})` : `#${studentId}`;

  if (tab === "guardians" && canEdit) {
    return (
      <div style={{ padding: "12px 14px" }}>
        <StudentGuardiansForm
          key={studentId}
          studentId={studentId}
          title={title}
          onDone={() => onTabChange("profile")}
        />
      </div>
    );
  }

  if (tab === "card" && canEdit) {
    return (
      <div style={{ padding: "12px 14px" }}>
        <StudentCardForm
          key={studentId}
          studentId={studentId}
          title={title}
          onDone={() => onTabChange("profile")}
        />
      </div>
    );
  }

  if (detail.isPending && !student) {
    return (
      <InspectorSection>
        <LoadingTable rows={4} cols={2} />
      </InspectorSection>
    );
  }

  if (!student) {
    return (
      <InspectorSection>
        {detail.error ? (
          <ErrorBanner message={detail.error.message} />
        ) : (
          <p className="mut fs13">Student not found or outside your campus scope.</p>
        )}
      </InspectorSection>
    );
  }

  if (editing && canEdit) {
    return (
      <InspectorSection title="Edit student">
        <StudentForm
          key={`${student.id}.${student.version}`}
          student={student}
          bare
          onDone={() => setEditing(false)}
        />
      </InspectorSection>
    );
  }

  return (
    <>
      {detail.error && (
        <InspectorSection>
          <ErrorBanner message={detail.error.message} />
        </InspectorSection>
      )}
      <InspectorSection title="Profile">
        <InspectorKV
          items={[
            { label: v.idLabel, value: student.admission_no, mono: true },
            {
              label: v.classCol,
              value: `${student.class_name}${student.section ? ` ${student.section}` : ""}`,
            },
            { label: "Campus", value: campusLabel.get(student.campus_id) ?? "—" },
            {
              label: "Status",
              value:
                student.status === "active" ? (
                  <span className="bd bd-green">active</span>
                ) : (
                  <span className="bd bd-gray num">
                    left{student.left_on ? ` ${formatDate(student.left_on)}` : ""}
                  </span>
                ),
            },
            { label: `${v.dest} transport`, value: student.transport ? "Yes" : "No" },
            {
              label: "Morning route",
              value: student.transport
                ? (routeCode.get(student.to_route_id ?? 0) ?? "Not assigned")
                : "—",
            },
            {
              label: "Afternoon route",
              value: student.transport
                ? (routeCode.get(student.from_route_id ?? 0) ?? "Not assigned")
                : "—",
            },
            {
              label: "UHF card",
              value: student.card ? `Assigned · ${student.card.uid}` : "Not assigned",
              mono: Boolean(student.card),
            },
            ...(student.special_needs_note
              ? [{ label: "Special needs", value: student.special_needs_note }]
              : []),
          ]}
        />
      </InspectorSection>
      <InspectorSection title="Student app login">
        <InspectorKV
          items={[
            { label: "Mobile", value: student.mobile || "Not set", mono: Boolean(student.mobile) },
            {
              label: "App access",
              value: (
                <span className={`bd ${student.app_access ? "bd-teal" : "bd-gray"}`}>
                  {student.app_access ? "enabled" : "off"}
                </span>
              ),
            },
            {
              label: "Language",
              value: LANGUAGE_LABELS[student.language ?? "en"] ?? (student.language ?? "en"),
            },
          ]}
        />
      </InspectorSection>
      {(canEdit || canExport) && (
        <InspectorSection title="Actions">
          {exportData.error && (
            <div className="mb12">
              <ErrorBanner message={exportData.error.message} />
            </div>
          )}
          <div className="row" style={{ gap: 8, flexWrap: "wrap" }}>
            {canEdit && (
              <button
                className="btn btn-sm btn-primary"
                type="button"
                onClick={() => setEditing(true)}
              >
                Edit profile
              </button>
            )}
            {canExport && (
              <button
                className="btn btn-sm btn-outline"
                type="button"
                title="Boardings with trip times, for a parent's request (recorded in the audit trail)"
                disabled={exportData.isPending}
                onClick={() => exportData.mutate(student.id)}
              >
                Export data
              </button>
            )}
          </div>
        </InspectorSection>
      )}
    </>
  );
}

function fieldsOf(s: Student): StudentFields {
  const { id: _id, version: _v, created_at: _c, card: _card, ...f } = s;
  return {
    ...f,
    mobile: f.mobile ?? "",
    app_access: f.app_access ?? false,
    language: f.language ?? "en",
  };
}

/** Optional values: blank → left out (the API stores null); no transport or a left status sends no stops/date. */
function clean(f: StudentFields): StudentFields {
  const mobile = f.mobile?.trim() ?? "";
  const out: StudentFields = {
    ...f,
    admission_no: f.admission_no.trim().toUpperCase(),
    language: f.language ?? "en",
    app_access: Boolean(mobile && f.app_access),
  };
  if (mobile) out.mobile = mobile;
  else delete out.mobile;
  if (!out.special_needs_note?.trim()) delete out.special_needs_note;
  if (out.status !== "left" || !out.left_on) delete out.left_on;
  if (!out.transport) {
    delete out.to_route_id;
    delete out.to_stop_id;
    delete out.from_route_id;
    delete out.from_stop_id;
  }
  for (const [r, s] of [
    ["to_route_id", "to_stop_id"],
    ["from_route_id", "from_stop_id"],
  ] as const) {
    if (!out[r] || !out[s]) {
      delete out[r];
      delete out[s];
    }
  }
  return out;
}

function StudentForm({
  student,
  bare = false,
  onDone,
  onSaved,
}: {
  student: Student | null;
  bare?: boolean;
  onDone: () => void;
  onSaved?: (s: Student) => void;
}) {
  const me = useMe();
  const v = useVocab();
  const campuses = useCampuses();
  const create = useCreateStudent();
  const update = useUpdateStudent(student?.id ?? 0);
  const ownCampus = me.data?.user?.campus_id ?? null;
  const choices = (campuses.data ?? []).filter(
    (c) =>
      (c.is_active || c.id === student?.campus_id) && (ownCampus == null || c.id === ownCampus),
  );
  const [f, setF] = useState<StudentFields>(
    student
      ? fieldsOf(student)
      : {
          campus_id: ownCampus ?? 0,
          admission_no: "",
          name: "",
          class_name: "",
          section: "",
          transport: true,
          status: "active",
          mobile: "",
          app_access: false,
          language: "en",
        },
  );
  const save = student ? update : create;
  const set = <K extends keyof StudentFields>(k: K, val: StudentFields[K]) =>
    setF({ ...f, [k]: val });
  const mobileTrimmed = (f.mobile ?? "").trim();
  const mobileValid = MOBILE.test(mobileTrimmed);
  const mobileTaken =
    save.error instanceof StudentConflictError && save.error.field === "mobile"
      ? save.error.message
      : null;
  // A new campus: the old routes belong to another campus.
  const setCampus = (id: number) =>
    setF({
      ...f,
      campus_id: id,
      to_route_id: undefined,
      to_stop_id: undefined,
      from_route_id: undefined,
      from_stop_id: undefined,
    });
  const incomplete =
    f.transport &&
    ((f.to_route_id != null && f.to_stop_id == null) ||
      (f.from_route_id != null && f.from_stop_id == null));

  const gridStyle = bare ? { gridTemplateColumns: "repeat(auto-fit, minmax(160px, 1fr))" } : undefined;
  const fields = (
    <>
      <div className="form-grid" style={gridStyle}>
        <Field label={v.idLabel}>
          <input
            className="inp num"
            required
            maxLength={20}
            pattern="[A-Za-z0-9/\-]+"
            value={f.admission_no}
            onChange={(e) => set("admission_no", e.target.value.toUpperCase())}
          />
        </Field>
        <Field label="Name">
          <input
            className="inp"
            required
            maxLength={120}
            value={f.name}
            onChange={(e) => set("name", e.target.value)}
          />
        </Field>
        <Field label={v.kind === "school" ? "Class" : "Department"}>
          <input
            className="inp"
            required
            placeholder={
              v.kind === "school"
                ? "Grade 5"
                : v.kind === "university"
                  ? "e.g. B.Tech CSE"
                  : "e.g. Grade 5 or CSE"
            }
            maxLength={30}
            value={f.class_name}
            onChange={(e) => set("class_name", e.target.value)}
          />
        </Field>
        <Field
          label={
            v.kind === "school"
              ? "Section"
              : v.kind === "university"
                ? "Semester"
                : "Section / Sem"
          }
        >
          <input
            className="inp"
            maxLength={10}
            value={f.section}
            onChange={(e) => set("section", e.target.value)}
          />
        </Field>
        <Field label="Campus">
          <select
            className="sel"
            required
            value={f.campus_id || ""}
            onChange={(e) => setCampus(Number(e.target.value))}
          >
            <option value="">—</option>
            {choices.map((c) => (
              <option key={c.id} value={c.id}>
                {c.code} · {c.name}
                {c.is_active ? "" : " (inactive)"}
              </option>
            ))}
          </select>
        </Field>
      </div>
      <div className="form-grid" style={gridStyle}>
        <Field label={`${v.dest} transport`}>
          <select
            className="sel"
            value={f.transport ? "yes" : "no"}
            onChange={(e) => set("transport", e.target.value === "yes")}
          >
            <option value="yes">Yes</option>
            <option value="no">No</option>
          </select>
        </Field>
        {f.transport && (
          <>
            <StopPicker
              label="Morning"
              direction="to_school"
              campusId={f.campus_id}
              routeId={f.to_route_id ?? null}
              stopId={f.to_stop_id ?? null}
              onChange={(r, s) =>
                setF({ ...f, to_route_id: r ?? undefined, to_stop_id: s ?? undefined })
              }
            />
            <StopPicker
              label="Afternoon"
              direction="from_school"
              campusId={f.campus_id}
              routeId={f.from_route_id ?? null}
              stopId={f.from_stop_id ?? null}
              onChange={(r, s) =>
                setF({ ...f, from_route_id: r ?? undefined, from_stop_id: s ?? undefined })
              }
            />
          </>
        )}
      </div>
      <div className="form-grid" style={gridStyle}>
        <Field label="Special needs (crew only)">
          <input
            className="inp"
            maxLength={300}
            placeholder="e.g. needs help on the step"
            value={f.special_needs_note ?? ""}
            onChange={(e) => set("special_needs_note", e.target.value)}
          />
        </Field>
        <Field label="Status">
          <select
            className="sel"
            value={f.status}
            onChange={(e) => set("status", e.target.value as StudentFields["status"])}
          >
            <option value="active">Active</option>
            <option value="left">Left</option>
          </select>
        </Field>
        {f.status === "left" && (
          <Field label="Left on">
            <input
              className="inp num"
              type="date"
              value={f.left_on ?? ""}
              onChange={(e) => set("left_on", e.target.value)}
            />
          </Field>
        )}
      </div>
      <div className="form-grid" style={gridStyle}>
        <Field label="Student mobile (optional)">
          <input
            className="inp num"
            type="tel"
            inputMode="numeric"
            maxLength={10}
            pattern="[6-9][0-9]{9}"
            placeholder="10-digit mobile for student app"
            aria-invalid={mobileTaken ? true : undefined}
            value={f.mobile ?? ""}
            onChange={(e) => {
              const next = e.target.value;
              setF({
                ...f,
                mobile: next,
                app_access: MOBILE.test(next.trim()) ? Boolean(f.app_access) : false,
              });
            }}
          />
          {mobileTrimmed !== "" && !mobileValid && (
            <span className="mut fs12">Enter a 10-digit mobile starting with 6–9.</span>
          )}
          {mobileTaken && (
            <span className="fs12" style={{ color: "var(--red-6)" }}>
              {mobileTaken}
            </span>
          )}
        </Field>
        <Field label="App language">
          <select
            className="sel"
            value={f.language ?? "en"}
            onChange={(e) => set("language", e.target.value as StudentFields["language"])}
          >
            {LANGUAGES.map(([code, label]) => (
              <option key={code} value={code}>
                {label}
              </option>
            ))}
          </select>
        </Field>
        <label className="chkrow" style={{ alignSelf: "end" }}>
          <input
            type="checkbox"
            checked={Boolean(f.app_access && mobileValid)}
            disabled={!mobileValid}
            onChange={(e) => set("app_access", e.target.checked)}
          />
          <span>App login enabled</span>
        </label>
      </div>
      {incomplete && (
        <ErrorBanner tone="warn" message="Choose a stop for each route, or no route." />
      )}
      {save.error && <ErrorBanner message={save.error.message} />}
      <div className="row" style={{ gap: 8 }}>
        <button className="btn btn-primary" type="submit" disabled={save.isPending || incomplete}>
          {student ? "Save" : "Add student"}
        </button>
        <button className="btn btn-outline" type="button" onClick={onDone}>
          Cancel
        </button>
      </div>
    </>
  );

  const onSubmit = (e: React.FormEvent) => {
    e.preventDefault();
    const opts = { onSuccess: (saved: Student) => (onSaved ? onSaved(saved) : onDone()) };
    const body = clean(f);
    if (student) update.mutate({ ...body, version: student.version }, opts);
    else create.mutate(body, opts);
  };

  if (bare) {
    return (
      <form style={{ display: "grid", gap: 14 }} onSubmit={onSubmit}>
        {fields}
      </form>
    );
  }

  return (
    <form className="card mb16" onSubmit={onSubmit}>
      <div className="card-h">
        <span className="card-t">{student ? `Edit ${student.name}` : "Add student"}</span>
      </div>
      <div className="card-b" style={{ display: "grid", gap: 14 }}>
        {fields}
      </div>
    </form>
  );
}

/** One direction: a route of the campus running that way, then one of its active stops. */
function StopPicker(props: {
  label: string;
  direction: Direction;
  campusId: number;
  routeId: number | null;
  stopId: number | null;
  onChange: (route: number | null, stop: number | null) => void;
}) {
  const routes = useRoutes();
  const stops = useRouteStops(props.routeId ?? 0);
  const choices = (routes.data ?? []).filter(
    (r) =>
      r.campus_id === props.campusId &&
      r.direction === props.direction &&
      (r.is_active || r.id === props.routeId),
  );
  return (
    <>
      <Field label={`${props.label} route`}>
        <select
          className="sel"
          value={props.routeId ?? ""}
          disabled={!props.campusId}
          onChange={(e) => props.onChange(e.target.value ? Number(e.target.value) : null, null)}
        >
          <option value="">None</option>
          {choices.map((r) => (
            <option key={r.id} value={r.id}>
              {r.code} · {r.name}
              {r.is_active ? "" : " (inactive)"}
            </option>
          ))}
        </select>
      </Field>
      {props.routeId != null && (
        <Field label={`${props.label} stop`}>
          <select
            className="sel"
            required
            value={props.stopId ?? ""}
            onChange={(e) =>
              props.onChange(props.routeId, e.target.value ? Number(e.target.value) : null)
            }
          >
            <option value="">—</option>
            {(stops.data?.stops ?? []).map((s) => (
              <option key={s.id} value={s.id}>
                {s.seq}. {s.name}
              </option>
            ))}
            {props.stopId != null &&
              stops.data &&
              !(stops.data.stops ?? []).some((s) => s.id === props.stopId) && (
                <option value={props.stopId}>(removed stop)</option>
              )}
          </select>
        </Field>
      )}
    </>
  );
}
