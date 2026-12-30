import { useId, useState } from "react";
import { useMe } from "../api/auth";
import {
  type Settings,
  SettingsConflictError,
  type SettingsUpdate,
  useSettings,
  useUpdateSettings,
} from "../api/settings";
import { paiseFromRupees, rupees } from "../lib/money";
import { can } from "../lib/perms";
import { useVocab, type Vocab } from "../lib/vocab";
import { Field } from "../shell/field";
import { ErrorBanner, LoadingTable, PageHeader } from "../shell/ui";

const WEEKDAYS = [
  { value: 1, label: "Mon" },
  { value: 2, label: "Tue" },
  { value: 3, label: "Wed" },
  { value: 4, label: "Thu" },
  { value: 5, label: "Fri" },
  { value: 6, label: "Sat" },
  { value: 7, label: "Sun" },
] as const;

function normalizeDays(days: number[] | null | undefined): number[] {
  const unique = new Set<number>();
  for (const d of days ?? []) {
    if (Number.isInteger(d) && d >= 1 && d <= 7) unique.add(d);
  }
  return Array.from(unique).sort((a, b) => a - b);
}

/** Exact integer paise → decimal rupee string without floating-point arithmetic. */
function formatPaiseForInput(paise: number): string {
  const safe = Math.max(0, Math.trunc(paise));
  const whole = Math.floor(safe / 100);
  const frac = safe % 100;
  return frac === 0 ? String(whole) : `${whole}.${String(frac).padStart(2, "0")}`;
}

function parseIntInRange(raw: string, min: number, max: number): number | null {
  const trimmed = raw.trim();
  if (!/^\d+$/.test(trimmed)) return null;
  const n = Number(trimmed);
  if (!Number.isSafeInteger(n) || n < min || n > max) return null;
  return n;
}

/** `/settings`: full school settings (thresholds, notifications, retention, student app, maintenance defaults, platform flags). */
export function SettingsPage() {
  const me = useMe();
  const vocab = useVocab();
  const perms = new Set(me.data?.permissions ?? []);
  const canView = can(perms, "settings");
  const allCampus = me.data?.user?.campus_id == null;
  const readOnly = !!me.data?.read_only;
  const canEdit = canView && allCampus && !readOnly;

  const settings = useSettings(canView);
  const update = useUpdateSettings();
  const [reloadSeq, setReloadSeq] = useState(0);
  const [showSaved, setShowSaved] = useState(false);

  const isConflict = update.error instanceof SettingsConflictError;

  const handleReload = async () => {
    setShowSaved(false);
    const res = await settings.refetch();
    if (!res.error) {
      update.reset();
      setReloadSeq((n) => n + 1);
    }
  };

  return (
    <>
      <PageHeader
        title={`${vocab.dest} settings`}
        subtitle="Configure trip thresholds, guardian alerts, data retention, student access, and maintenance defaults."
      />
      {!canView ? (
        <ErrorBanner
          tone="info"
          message="You need settings permission to view school settings."
        />
      ) : (
        <div className="settings-stack">
          {!allCampus && (
            <ErrorBanner
              tone="info"
              message="Only all-campus administrators can change school settings. Values below are read-only."
            />
          )}
          {readOnly && allCampus && (
            <ErrorBanner
              tone="info"
              message="This school is currently read-only. Changes are disabled."
            />
          )}
          {settings.error && <ErrorBanner message={settings.error.message} />}
          {showSaved && <ErrorBanner tone="ok" message="Settings saved." />}
          {isConflict && (
            <ErrorBanner
              tone="warn"
              message={
                <div className="settings-banner-row">
                  <span>
                    Settings were updated by another admin. Reload latest settings to review and
                    save again.
                  </span>
                  <button
                    type="button"
                    className="btn btn-outline btn-sm"
                    disabled={settings.isFetching}
                    onClick={() => {
                      void handleReload();
                    }}
                  >
                    {settings.isFetching ? "Reloading…" : "Reload"}
                  </button>
                </div>
              }
            />
          )}
          {settings.isPending && !settings.data ? (
            <section className="card">
              <LoadingTable rows={5} cols={3} />
            </section>
          ) : (
            settings.data && (
              <SettingsForm
                key={`${settings.data.version}:${reloadSeq}`}
                settings={settings.data}
                vocab={vocab}
                canEdit={canEdit}
                isPending={update.isPending}
                errorMessage={!isConflict ? (update.error?.message ?? null) : null}
                onDirty={() => {
                  if (showSaved) setShowSaved(false);
                }}
                onSave={(body) => {
                  setShowSaved(false);
                  update.mutate(body, {
                    onSuccess: () => setShowSaved(true),
                  });
                }}
              />
            )
          )}
        </div>
      )}
    </>
  );
}

interface DraftState {
  approachMinutes: string;
  delayAlertMinutes: string;
  speedLimitKmph: string;
  schoolDays: number[];
  notifyTripStarted: boolean;
  notifyApproaching: boolean;
  notifyBoarded: boolean;
  notifyAlighted: boolean;
  notifyArrivedSchool: boolean;
  notifyDelay: boolean;
  smsFallback: boolean;
  positionRetentionDays: string;
  photoRetentionDays: string;
  studentLoginEnabled: boolean;
  studentSelfAbsence: boolean;
  workOrderApprovalRupees: string;
  defaultServiceIntervalDays: string;
  defaultServiceIntervalKm: string;
}

function draftFromSettings(s: Settings): DraftState {
  return {
    approachMinutes: String(s.approach_minutes),
    delayAlertMinutes: String(s.delay_alert_minutes),
    speedLimitKmph: String(s.speed_limit_kmph),
    schoolDays: normalizeDays(s.school_days),
    notifyTripStarted: s.notify_trip_started,
    notifyApproaching: s.notify_approaching,
    notifyBoarded: s.notify_boarded,
    notifyAlighted: s.notify_alighted,
    notifyArrivedSchool: s.notify_arrived_school,
    notifyDelay: s.notify_delay,
    smsFallback: s.sms_fallback,
    positionRetentionDays: String(s.position_retention_days),
    photoRetentionDays: String(s.photo_retention_days),
    studentLoginEnabled: s.student_login_enabled,
    studentSelfAbsence: s.student_self_absence,
    workOrderApprovalRupees: formatPaiseForInput(s.work_order_approval_paise),
    defaultServiceIntervalDays: String(s.default_service_interval_days),
    defaultServiceIntervalKm: String(s.default_service_interval_km),
  };
}

function SettingsForm({
  settings,
  vocab,
  canEdit,
  isPending,
  errorMessage,
  onDirty,
  onSave,
}: {
  settings: Settings;
  vocab: Vocab;
  canEdit: boolean;
  isPending: boolean;
  errorMessage: string | null;
  onDirty: () => void;
  onSave: (body: SettingsUpdate) => void;
}) {
  const initialDays = normalizeDays(settings.school_days);
  const [draft, setDraft] = useState<DraftState>(() => draftFromSettings(settings));
  const [lastDayNotice, setLastDayNotice] = useState(false);

  const patchDraft = <K extends keyof DraftState>(key: K, value: DraftState[K]) => {
    onDirty();
    setDraft((prev) => ({ ...prev, [key]: value }));
  };

  const toggleDay = (day: number) => {
    if (!canEdit || isPending) return;
    if (draft.schoolDays.includes(day)) {
      if (draft.schoolDays.length <= 1) {
        setLastDayNotice(true);
        return;
      }
      setLastDayNotice(false);
      onDirty();
      setDraft((prev) => ({ ...prev, schoolDays: prev.schoolDays.filter((d) => d !== day) }));
      return;
    }
    setLastDayNotice(false);
    onDirty();
    setDraft((prev) => ({
      ...prev,
      schoolDays: [...prev.schoolDays, day].sort((a, b) => a - b),
    }));
  };

  // Strict parsing & bounds matching backend contract
  const approachMinutes = parseIntInRange(draft.approachMinutes, 1, 30);
  const delayAlertMinutes = parseIntInRange(draft.delayAlertMinutes, 3, 60);
  const speedLimitKmph = parseIntInRange(draft.speedLimitKmph, 20, 80);
  const positionRetentionDays = parseIntInRange(draft.positionRetentionDays, 7, 90);
  const photoRetentionDays = parseIntInRange(draft.photoRetentionDays, 1, 90);
  const workOrderApprovalPaise = paiseFromRupees(draft.workOrderApprovalRupees);
  const defaultServiceIntervalDays = parseIntInRange(draft.defaultServiceIntervalDays, 7, 730);
  const defaultServiceIntervalKm = parseIntInRange(draft.defaultServiceIntervalKm, 500, 50000);

  const fieldErrors = {
    approachMinutes: approachMinutes === null ? "Enter a whole number between 1 and 30." : null,
    delayAlertMinutes: delayAlertMinutes === null ? "Enter a whole number between 3 and 60." : null,
    speedLimitKmph: speedLimitKmph === null ? "Enter a whole number between 20 and 80." : null,
    schoolDays: draft.schoolDays.length === 0 ? "Select at least one active day." : null,
    positionRetentionDays:
      positionRetentionDays === null ? "Enter a whole number between 7 and 90." : null,
    photoRetentionDays:
      photoRetentionDays === null ? "Enter a whole number between 1 and 90." : null,
    workOrderApprovalRupees:
      workOrderApprovalPaise === null ? "Enter a valid amount in ₹ (0 or more, up to 2 decimals)." : null,
    defaultServiceIntervalDays:
      defaultServiceIntervalDays === null ? "Enter a whole number between 7 and 730." : null,
    defaultServiceIntervalKm:
      defaultServiceIntervalKm === null ? "Enter a whole number between 500 and 50,000." : null,
  };
  const hasErrors = Object.values(fieldErrors).some((e) => e !== null);

  // Build minimal PATCH diff + optimistic-lock version
  const updateBody: SettingsUpdate = { version: settings.version };
  let dirtyCount = 0;

  if (approachMinutes !== settings.approach_minutes) {
    dirtyCount++;
    if (approachMinutes !== null) updateBody.approach_minutes = approachMinutes;
  }
  if (delayAlertMinutes !== settings.delay_alert_minutes) {
    dirtyCount++;
    if (delayAlertMinutes !== null) updateBody.delay_alert_minutes = delayAlertMinutes;
  }
  if (speedLimitKmph !== settings.speed_limit_kmph) {
    dirtyCount++;
    if (speedLimitKmph !== null) updateBody.speed_limit_kmph = speedLimitKmph;
  }
  if (draft.schoolDays.join(",") !== initialDays.join(",")) {
    dirtyCount++;
    updateBody.school_days = draft.schoolDays;
  }
  if (draft.notifyTripStarted !== settings.notify_trip_started) {
    dirtyCount++;
    updateBody.notify_trip_started = draft.notifyTripStarted;
  }
  if (draft.notifyApproaching !== settings.notify_approaching) {
    dirtyCount++;
    updateBody.notify_approaching = draft.notifyApproaching;
  }
  if (draft.notifyBoarded !== settings.notify_boarded) {
    dirtyCount++;
    updateBody.notify_boarded = draft.notifyBoarded;
  }
  if (draft.notifyAlighted !== settings.notify_alighted) {
    dirtyCount++;
    updateBody.notify_alighted = draft.notifyAlighted;
  }
  if (draft.notifyArrivedSchool !== settings.notify_arrived_school) {
    dirtyCount++;
    updateBody.notify_arrived_school = draft.notifyArrivedSchool;
  }
  if (draft.notifyDelay !== settings.notify_delay) {
    dirtyCount++;
    updateBody.notify_delay = draft.notifyDelay;
  }
  if (draft.smsFallback !== settings.sms_fallback) {
    dirtyCount++;
    updateBody.sms_fallback = draft.smsFallback;
  }
  if (positionRetentionDays !== settings.position_retention_days) {
    dirtyCount++;
    if (positionRetentionDays !== null) updateBody.position_retention_days = positionRetentionDays;
  }
  if (photoRetentionDays !== settings.photo_retention_days) {
    dirtyCount++;
    if (photoRetentionDays !== null) updateBody.photo_retention_days = photoRetentionDays;
  }
  if (draft.studentLoginEnabled !== settings.student_login_enabled) {
    dirtyCount++;
    updateBody.student_login_enabled = draft.studentLoginEnabled;
  }
  if (draft.studentSelfAbsence !== settings.student_self_absence) {
    dirtyCount++;
    updateBody.student_self_absence = draft.studentSelfAbsence;
  }
  if (workOrderApprovalPaise !== settings.work_order_approval_paise) {
    dirtyCount++;
    if (workOrderApprovalPaise !== null) {
      updateBody.work_order_approval_paise = workOrderApprovalPaise;
    }
  }
  if (defaultServiceIntervalDays !== settings.default_service_interval_days) {
    dirtyCount++;
    if (defaultServiceIntervalDays !== null) {
      updateBody.default_service_interval_days = defaultServiceIntervalDays;
    }
  }
  if (defaultServiceIntervalKm !== settings.default_service_interval_km) {
    dirtyCount++;
    if (defaultServiceIntervalKm !== null) {
      updateBody.default_service_interval_km = defaultServiceIntervalKm;
    }
  }

  const isDirty = dirtyCount > 0;
  const loweringPhotoRetention =
    photoRetentionDays !== null && photoRetentionDays < settings.photo_retention_days;
  const turningOffLogin = settings.student_login_enabled && !draft.studentLoginEnabled;
  const controlsDisabled = !canEdit || isPending;

  const handleReset = () => {
    setLastDayNotice(false);
    setDraft(draftFromSettings(settings));
  };

  return (
    <form
      className="settings-stack"
      noValidate
      onSubmit={(e) => {
        e.preventDefault();
        if (!canEdit || !isDirty || hasErrors || isPending) return;
        onSave(updateBody);
      }}
    >
      {/* 1. Trip & Safety Thresholds */}
      <section className="card">
        <div className="card-h">
          <span className="card-t">Trip & safety thresholds</span>
          <span className="mut fs12 settings-count">
            {draft.schoolDays.length} {draft.schoolDays.length === 1 ? "active day" : "active days"}
          </span>
        </div>
        <div className="card-b" style={{ display: "grid", gap: 16 }}>
          <div className="settings-fields-3">
            <Field label="Approaching window">
              <div className="settings-input-wrap">
                <input
                  className="inp has-suffix tabular"
                  type="text"
                  inputMode="numeric"
                  value={draft.approachMinutes}
                  disabled={controlsDisabled}
                  aria-invalid={fieldErrors.approachMinutes !== null}
                  onChange={(e) => patchDraft("approachMinutes", e.target.value)}
                />
                <span className="settings-input-suffix">min</span>
              </div>
              {fieldErrors.approachMinutes ? (
                <p className="settings-err">{fieldErrors.approachMinutes}</p>
              ) : (
                <p className="settings-hint">Alert window before stop ETA (1–30).</p>
              )}
            </Field>
            <Field label="Delay alert threshold">
              <div className="settings-input-wrap">
                <input
                  className="inp has-suffix tabular"
                  type="text"
                  inputMode="numeric"
                  value={draft.delayAlertMinutes}
                  disabled={controlsDisabled}
                  aria-invalid={fieldErrors.delayAlertMinutes !== null}
                  onChange={(e) => patchDraft("delayAlertMinutes", e.target.value)}
                />
                <span className="settings-input-suffix">min</span>
              </div>
              {fieldErrors.delayAlertMinutes ? (
                <p className="settings-err">{fieldErrors.delayAlertMinutes}</p>
              ) : (
                <p className="settings-hint">Flag trip delay past schedule (3–60).</p>
              )}
            </Field>
            <Field label="Bus speed limit">
              <div className="settings-input-wrap">
                <input
                  className="inp has-suffix tabular"
                  type="text"
                  inputMode="numeric"
                  value={draft.speedLimitKmph}
                  disabled={controlsDisabled}
                  aria-invalid={fieldErrors.speedLimitKmph !== null}
                  onChange={(e) => patchDraft("speedLimitKmph", e.target.value)}
                />
                <span className="settings-input-suffix">km/h</span>
              </div>
              {fieldErrors.speedLimitKmph ? (
                <p className="settings-err">{fieldErrors.speedLimitKmph}</p>
              ) : (
                <p className="settings-hint">Trigger overspeed alert above (20–80).</p>
              )}
            </Field>
          </div>

          <div className="settings-subhead">
            <div className="field">
              <span className="field-label">Active bus days</span>
              <div className="day-pills" role="group" aria-label="Active bus days">
                {WEEKDAYS.map((day) => {
                  const active = draft.schoolDays.includes(day.value);
                  return (
                    <button
                      key={day.value}
                      type="button"
                      className={`day-pill${active ? " is-active" : ""}`}
                      aria-pressed={active}
                      disabled={controlsDisabled}
                      onClick={() => toggleDay(day.value)}
                    >
                      {day.label}
                    </button>
                  );
                })}
              </div>
              <p className="settings-hint">
                {lastDayNotice
                  ? "At least one active day must stay selected."
                  : "Applies to scheduled trips generated from tomorrow."}
              </p>
              {fieldErrors.schoolDays && <p className="settings-err">{fieldErrors.schoolDays}</p>}
            </div>
          </div>
        </div>
      </section>

      {/* 2. Notification Switches */}
      <section className="card">
        <div className="card-h">
          <span className="card-t">Notification switches</span>
          <span className="mut fs12">Guardian pushes & SMS</span>
        </div>
        <div className="card-b">
          <div className="settings-toggle-list">
            <ToggleRow
              title="Trip started"
              description="Notify guardians when the bus starts a scheduled trip."
              checked={draft.notifyTripStarted}
              disabled={controlsDisabled}
              onChange={(v) => patchDraft("notifyTripStarted", v)}
            />
            <ToggleRow
              title="Approaching stop"
              description="Notify guardians when the bus enters the approaching window for their stop."
              checked={draft.notifyApproaching}
              disabled={controlsDisabled}
              onChange={(v) => patchDraft("notifyApproaching", v)}
            />
            <ToggleRow
              title="Boarded bus"
              description="Notify guardians when their child is confirmed on board."
              checked={draft.notifyBoarded}
              disabled={controlsDisabled}
              onChange={(v) => patchDraft("notifyBoarded", v)}
            />
            <ToggleRow
              title="Alighted bus"
              description="Notify guardians when their child gets off the bus."
              checked={draft.notifyAlighted}
              disabled={controlsDisabled}
              onChange={(v) => patchDraft("notifyAlighted", v)}
            />
            <ToggleRow
              title={`Arrived at ${vocab.destLower}`}
              description={`Notify guardians when a ${vocab.toDest.toLowerCase()} trip reaches the ${vocab.destLower}.`}
              checked={draft.notifyArrivedSchool}
              disabled={controlsDisabled}
              onChange={(v) => patchDraft("notifyArrivedSchool", v)}
            />
            <ToggleRow
              title="Delay alerts"
              description="Notify guardians when a trip exceeds the configured delay threshold."
              checked={draft.notifyDelay}
              disabled={controlsDisabled}
              onChange={(v) => patchDraft("notifyDelay", v)}
            />
            <ToggleRow
              title="SMS fallback"
              description="Applies only to guardians without the app installed or active push notifications."
              checked={draft.smsFallback}
              disabled={controlsDisabled}
              onChange={(v) => patchDraft("smsFallback", v)}
            />
          </div>
        </div>
      </section>

      {/* 3. Data Retention */}
      <section className="card">
        <div className="card-h">
          <span className="card-t">Data retention</span>
          <span className="mut fs12">Automatic expiry</span>
        </div>
        <div className="card-b" style={{ display: "grid", gap: 14 }}>
          <div className="settings-fields-2">
            <Field label="Position & event retention">
              <div className="settings-input-wrap">
                <input
                  className="inp has-suffix tabular"
                  type="text"
                  inputMode="numeric"
                  value={draft.positionRetentionDays}
                  disabled={controlsDisabled}
                  aria-invalid={fieldErrors.positionRetentionDays !== null}
                  onChange={(e) => patchDraft("positionRetentionDays", e.target.value)}
                />
                <span className="settings-input-suffix">days</span>
              </div>
              {fieldErrors.positionRetentionDays ? (
                <p className="settings-err">{fieldErrors.positionRetentionDays}</p>
              ) : (
                <p className="settings-hint">GPS trails and unit events expire after 7–90 days.</p>
              )}
            </Field>
            <Field label="Photo retention">
              <div className="settings-input-wrap">
                <input
                  className="inp has-suffix tabular"
                  type="text"
                  inputMode="numeric"
                  value={draft.photoRetentionDays}
                  disabled={controlsDisabled}
                  aria-invalid={fieldErrors.photoRetentionDays !== null}
                  onChange={(e) => patchDraft("photoRetentionDays", e.target.value)}
                />
                <span className="settings-input-suffix">days</span>
              </div>
              {fieldErrors.photoRetentionDays ? (
                <p className="settings-err">{fieldErrors.photoRetentionDays}</p>
              ) : (
                <p className="settings-hint">Boarding and incident photos expire after 1–90 days.</p>
              )}
            </Field>
          </div>
          {loweringPhotoRetention && (
            <ErrorBanner
              tone="warn"
              message="Shortening photo retention immediately updates expiry on stored photos."
            />
          )}
        </div>
      </section>

      {/* 4. Student App & Maintenance Defaults */}
      <section className="card">
        <div className="card-h">
          <span className="card-t">Student app & maintenance defaults</span>
          <span className={`bd ${settings.student_login_enabled ? "bd-green" : "bd-gray"}`}>
            {settings.student_login_enabled ? "sign-in on" : "sign-in off"}
          </span>
        </div>
        <div className="card-b" style={{ display: "grid", gap: 16 }}>
          <div className="settings-toggle-list">
            <ToggleRow
              title="Enable student app sign-in (OTP)"
              description="Students with App login enabled and a 10-digit mobile number on their profile can sign in with OTP. Disabling student login signs out active student app sessions."
              checked={draft.studentLoginEnabled}
              disabled={controlsDisabled}
              onChange={(v) => patchDraft("studentLoginEnabled", v)}
            />
            <ToggleRow
              title="Allow students to mark own absence"
              description="Signed-in students can mark or cancel their own upcoming absence. Linked guardians are notified automatically for every change."
              checked={draft.studentSelfAbsence}
              disabled={controlsDisabled}
              onChange={(v) => patchDraft("studentSelfAbsence", v)}
            />
          </div>

          {turningOffLogin && (
            <ErrorBanner
              tone="warn"
              message="Saving will immediately sign out all currently logged-in students."
            />
          )}
          {draft.studentSelfAbsence && !draft.studentLoginEnabled && (
            <ErrorBanner
              tone="info"
              message="Student app sign-in is off, so students cannot mark absences until sign-in is enabled."
            />
          )}

          <div className="settings-subhead">
            <h3 className="settings-subhead-title">Maintenance defaults</h3>
            <div className="settings-fields-3">
              <Field label="Work-order approval threshold">
                <div className="settings-input-wrap">
                  <span className="settings-input-prefix" aria-hidden="true">
                    ₹
                  </span>
                  <input
                    className="inp has-prefix tabular"
                    type="text"
                    inputMode="decimal"
                    value={draft.workOrderApprovalRupees}
                    disabled={controlsDisabled}
                    aria-invalid={fieldErrors.workOrderApprovalRupees !== null}
                    onChange={(e) => patchDraft("workOrderApprovalRupees", e.target.value)}
                  />
                </div>
                {fieldErrors.workOrderApprovalRupees ? (
                  <p className="settings-err">{fieldErrors.workOrderApprovalRupees}</p>
                ) : (
                  <p className="settings-hint">
                    {workOrderApprovalPaise !== null && workOrderApprovalPaise > 0
                      ? `Orders above ${rupees(workOrderApprovalPaise)} need ${vocab.office.toLowerCase()} approval.`
                      : `Orders above ₹0 need ${vocab.office.toLowerCase()} approval.`}
                  </p>
                )}
              </Field>
              <Field label="Default service interval (days)">
                <div className="settings-input-wrap">
                  <input
                    className="inp has-suffix tabular"
                    type="text"
                    inputMode="numeric"
                    value={draft.defaultServiceIntervalDays}
                    disabled={controlsDisabled}
                    aria-invalid={fieldErrors.defaultServiceIntervalDays !== null}
                    onChange={(e) => patchDraft("defaultServiceIntervalDays", e.target.value)}
                  />
                  <span className="settings-input-suffix">days</span>
                </div>
                {fieldErrors.defaultServiceIntervalDays ? (
                  <p className="settings-err">{fieldErrors.defaultServiceIntervalDays}</p>
                ) : (
                  <p className="settings-hint">Routine service schedule (7–730).</p>
                )}
              </Field>
              <Field label="Default service interval (km)">
                <div className="settings-input-wrap">
                  <input
                    className="inp has-suffix tabular"
                    type="text"
                    inputMode="numeric"
                    value={draft.defaultServiceIntervalKm}
                    disabled={controlsDisabled}
                    aria-invalid={fieldErrors.defaultServiceIntervalKm !== null}
                    onChange={(e) => patchDraft("defaultServiceIntervalKm", e.target.value)}
                  />
                  <span className="settings-input-suffix">km</span>
                </div>
                {fieldErrors.defaultServiceIntervalKm ? (
                  <p className="settings-err">{fieldErrors.defaultServiceIntervalKm}</p>
                ) : (
                  <p className="settings-hint">Odometer interval (500–50,000).</p>
                )}
              </Field>
            </div>
          </div>
        </div>
      </section>

      {/* 5. Platform-Managed Features */}
      <PlatformFeaturesCard settings={settings} />

      {errorMessage && <ErrorBanner message={errorMessage} />}

      {canEdit && (
        <div className="settings-save-bar">
          <span className="settings-save-meta">
            {isDirty
              ? `${dirtyCount} unsaved ${dirtyCount === 1 ? "change" : "changes"}`
              : `All changes saved · v${settings.version}`}
          </span>
          <div className="settings-save-actions">
            {isDirty && (
              <button
                className="btn btn-outline"
                type="button"
                disabled={isPending}
                onClick={handleReset}
              >
                Reset
              </button>
            )}
            <button
              className="btn btn-primary"
              type="submit"
              disabled={!isDirty || hasErrors || isPending}
            >
              {isPending ? "Saving…" : "Save changes"}
            </button>
          </div>
        </div>
      )}
    </form>
  );
}

function ToggleRow({
  title,
  description,
  checked,
  disabled,
  onChange,
}: {
  title: string;
  description: string;
  checked: boolean;
  disabled: boolean;
  onChange: (next: boolean) => void;
}) {
  const id = useId();
  const descId = `${id}-desc`;
  return (
    <div className="settings-toggle-row">
      <div className="settings-toggle-copy">
        <label htmlFor={id} className="settings-toggle-title">
          {title}
        </label>
        <p id={descId} className="settings-hint">
          {description}
        </p>
      </div>
      <button
        id={id}
        type="button"
        role="switch"
        aria-checked={checked}
        aria-describedby={descId}
        disabled={disabled}
        className={`sw${checked ? " is-on" : ""}`}
        onClick={() => onChange(!checked)}
      >
        <span className="sw-thumb" aria-hidden="true" />
      </button>
    </div>
  );
}

function PlatformFeaturesCard({ settings }: { settings: Settings }) {
  return (
    <section className="card">
      <div className="card-h">
        <span className="card-t">Platform-managed features</span>
        <span className="mut fs12">Managed by Previa</span>
      </div>
      <div className="card-b">
        <div className="settings-toggle-list">
          <div className="settings-toggle-row">
            <div className="settings-toggle-copy">
              <div className="settings-toggle-title">Live location</div>
              <p className="settings-hint">Bus GPS tracking during active trips.</p>
            </div>
            <span className={`bd ${settings.live_location ? "bd-green" : "bd-gray"}`}>
              {settings.live_location ? "on" : "off"}
            </span>
          </div>
          <div className="settings-toggle-row">
            <div className="settings-toggle-copy">
              <div className="settings-toggle-title">Boarding photos</div>
              <p className="settings-hint">Photo capture when a student boards.</p>
            </div>
            <span className={`bd ${settings.photo_on_tap ? "bd-green" : "bd-gray"}`}>
              {settings.photo_on_tap ? "on" : "off"}
            </span>
          </div>
        </div>
      </div>
    </section>
  );
}
