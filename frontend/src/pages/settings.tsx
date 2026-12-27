import { useState } from "react";
import { useMe } from "../api/auth";
import {
  type Settings,
  type SettingsUpdate,
  useSettings,
  useUpdateSettings,
} from "../api/settings";
import { can } from "../lib/perms";
import { ErrorBanner, LoadingTable, PageHeader } from "../shell/ui";

/** `/settings`: student app OTP sign-in and self-absence toggles, plus read-only platform flags (M8R.33). */
export function SettingsPage() {
  const me = useMe();
  const perms = new Set(me.data?.permissions ?? []);
  const canView = can(perms, "settings");
  const allCampus = me.data?.user?.campus_id == null;
  const readOnly = !!me.data?.read_only;
  const canEdit = canView && allCampus && !readOnly;

  const settings = useSettings(canView);
  const update = useUpdateSettings();

  return (
    <>
      <PageHeader
        title="Student app access"
        subtitle="Control student OTP sign-in and self-service absence reporting."
      />
      {!canView ? (
        <ErrorBanner
          tone="info"
          message="You need settings permission to view student app access settings."
        />
      ) : (
        <>
          {!allCampus && (
            <ErrorBanner
              tone="info"
              className="mb16"
              message="Only all-campus administrators can change student app settings."
            />
          )}
          {readOnly && allCampus && (
            <ErrorBanner
              tone="info"
              className="mb16"
              message="This school is currently read-only. Changes are disabled."
            />
          )}
          {settings.error && <ErrorBanner className="mb16" message={settings.error.message} />}
          {update.isSuccess && (
            <ErrorBanner tone="ok" className="mb16" message="Settings saved." />
          )}
          {settings.isPending && !settings.data ? (
            <section className="card">
              <LoadingTable rows={2} cols={2} />
            </section>
          ) : (
            settings.data && (
              <div style={{ display: "grid", gap: 16, maxWidth: 680 }}>
                <StudentAccessForm
                  key={`${settings.data.student_login_enabled}.${settings.data.student_self_absence}`}
                  settings={settings.data}
                  canEdit={canEdit}
                  isPending={update.isPending}
                  errorMessage={update.error?.message ?? null}
                  onSave={(body) => update.mutate(body)}
                />
                <PlatformFeaturesCard settings={settings.data} />
              </div>
            )
          )}
        </>
      )}
    </>
  );
}

function StudentAccessForm({
  settings,
  canEdit,
  isPending,
  errorMessage,
  onSave,
}: {
  settings: Settings;
  canEdit: boolean;
  isPending: boolean;
  errorMessage: string | null;
  onSave: (body: SettingsUpdate) => void;
}) {
  const [loginEnabled, setLoginEnabled] = useState(settings.student_login_enabled);
  const [selfAbsence, setSelfAbsence] = useState(settings.student_self_absence);
  const dirty =
    loginEnabled !== settings.student_login_enabled ||
    selfAbsence !== settings.student_self_absence;
  const turningOffLogin = settings.student_login_enabled && !loginEnabled;

  return (
    <form
      className="card"
      onSubmit={(e) => {
        e.preventDefault();
        if (!canEdit || !dirty) return;
        onSave({
          student_login_enabled: loginEnabled,
          student_self_absence: selfAbsence,
        });
      }}
    >
      <div className="card-h">
        <span className="card-t">Student app access</span>
        <span className={`bd ${settings.student_login_enabled ? "bd-green" : "bd-gray"}`}>
          {settings.student_login_enabled ? "sign-in on" : "sign-in off"}
        </span>
      </div>
      <div className="card-b" style={{ display: "grid", gap: 16 }}>
        <div style={{ display: "grid", gap: 4 }}>
          <label className="chkrow">
            <input
              type="checkbox"
              checked={loginEnabled}
              disabled={!canEdit || isPending}
              onChange={(e) => setLoginEnabled(e.target.checked)}
            />
            <span className="sb6">Enable student app sign-in (OTP)</span>
          </label>
          <p className="mut fs12" style={{ margin: "0 0 0 26px" }}>
            Students with App login enabled and a 10-digit mobile number on their profile can sign
            in with OTP. Disabling this signs out active student sessions immediately.
          </p>
        </div>
        <div style={{ display: "grid", gap: 4 }}>
          <label className="chkrow">
            <input
              type="checkbox"
              checked={selfAbsence}
              disabled={!canEdit || isPending}
              onChange={(e) => setSelfAbsence(e.target.checked)}
            />
            <span className="sb6">Allow students to mark own absence</span>
          </label>
          <p className="mut fs12" style={{ margin: "0 0 0 26px" }}>
            Signed-in students can mark or cancel their own upcoming absence. Linked guardians are
            notified automatically for every change.
          </p>
        </div>
        {turningOffLogin && (
          <ErrorBanner
            tone="warn"
            message="Saving will immediately sign out all currently logged-in students."
          />
        )}
        {selfAbsence && !loginEnabled && (
          <ErrorBanner
            tone="info"
            message="Student app sign-in is off, so students cannot mark absences until sign-in is enabled."
          />
        )}
        {errorMessage && <ErrorBanner message={errorMessage} />}
        {canEdit && (
          <div className="row" style={{ gap: 8 }}>
            <button className="btn btn-primary" type="submit" disabled={!dirty || isPending}>
              {isPending ? "Saving…" : "Save changes"}
            </button>
            {dirty && (
              <button
                className="btn btn-outline"
                type="button"
                disabled={isPending}
                onClick={() => {
                  setLoginEnabled(settings.student_login_enabled);
                  setSelfAbsence(settings.student_self_absence);
                }}
              >
                Reset
              </button>
            )}
          </div>
        )}
      </div>
    </form>
  );
}

function PlatformFeaturesCard({ settings }: { settings: Settings }) {
  return (
    <section className="card">
      <div className="card-h">
        <span className="card-t">Platform features</span>
        <span className="mut fs12">Managed by Previa</span>
      </div>
      <div className="card-b" style={{ display: "grid", gap: 10 }}>
        <div className="row" style={{ justifyContent: "space-between", alignItems: "center" }}>
          <div>
            <div className="sb6">Live location</div>
            <div className="mut fs12">Bus GPS tracking during active trips.</div>
          </div>
          <span className={`bd ${settings.live_location ? "bd-green" : "bd-gray"}`}>
            {settings.live_location ? "on" : "off"}
          </span>
        </div>
        <div
          className="row"
          style={{
            justifyContent: "space-between",
            alignItems: "center",
            paddingTop: 10,
            borderTop: "1px solid var(--line)",
          }}
        >
          <div>
            <div className="sb6">Boarding photos</div>
            <div className="mut fs12">Photo capture when a student boards.</div>
          </div>
          <span className={`bd ${settings.photo_on_tap ? "bd-green" : "bd-gray"}`}>
            {settings.photo_on_tap ? "on" : "off"}
          </span>
        </div>
      </div>
    </section>
  );
}
