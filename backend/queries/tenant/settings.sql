-- School portal: Settings (M8R.33, M12.1, docs/04). RLS limits every query to the session's tenant.

-- name: GetTenantSettings :one
-- Portal → Settings screen (read-only). Missing row falls back to table defaults.
SELECT coalesce(ts.version, 1)::int AS version,
       coalesce(ts.approach_minutes, 5)::smallint AS approach_minutes,
       coalesce(ts.delay_alert_minutes, 10)::smallint AS delay_alert_minutes,
       coalesce(ts.speed_limit_kmph, 40)::smallint AS speed_limit_kmph,
       coalesce(ts.school_days, '{1,2,3,4,5}'::smallint[])::smallint[] AS school_days,
       coalesce(ts.notify_trip_started, true)::boolean AS notify_trip_started,
       coalesce(ts.notify_approach, true)::boolean AS notify_approaching,
       coalesce(ts.notify_board, true)::boolean AS notify_boarded,
       coalesce(ts.notify_alight, true)::boolean AS notify_alighted,
       coalesce(ts.notify_arrived_school, true)::boolean AS notify_arrived_school,
       coalesce(ts.notify_delay, true)::boolean AS notify_delay,
       coalesce(ts.sms_fallback, false)::boolean AS sms_fallback,
       coalesce(ts.position_retention_days, 30)::smallint AS position_retention_days,
       coalesce(ts.photo_retention_days, 30)::smallint AS photo_retention_days,
       coalesce(ts.live_location, false)::boolean AS live_location,
       coalesce(ts.photo_on_tap, false)::boolean AS photo_on_tap,
       coalesce(ts.student_login_enabled, false)::boolean AS student_login_enabled,
       coalesce(ts.student_self_absence, false)::boolean AS student_self_absence,
       coalesce(ts.work_order_approval_paise, 500000)::bigint AS work_order_approval_paise,
       coalesce(ts.default_service_interval_days, 90)::int AS default_service_interval_days,
       coalesce(ts.default_service_interval_km, 5000)::int AS default_service_interval_km
FROM (SELECT 1) AS one
LEFT JOIN tenant_settings ts ON ts.tenant_id = app_tenant();

-- name: LockTenantSettings :one
-- Portal → PATCH /school/settings: lock the settings row before updating so version checks, retention shortening,
-- and student session revocation are consistent.
SELECT version,
       approach_minutes,
       delay_alert_minutes,
       speed_limit_kmph,
       school_days,
       notify_trip_started,
       notify_approach AS notify_approaching,
       notify_board AS notify_boarded,
       notify_alight AS notify_alighted,
       notify_arrived_school,
       notify_delay,
       sms_fallback,
       position_retention_days,
       photo_retention_days,
       live_location,
       photo_on_tap,
       student_login_enabled,
       student_self_absence,
       work_order_approval_paise,
       default_service_interval_days,
       default_service_interval_km
FROM tenant_settings
FOR UPDATE;

-- name: UpdateTenantSettings :one
-- Portal → PATCH /school/settings: updates school settings conditionally on expected_version and bumps version.
INSERT INTO tenant_settings (
    tenant_id,
    approach_minutes,
    delay_alert_minutes,
    speed_limit_kmph,
    school_days,
    notify_trip_started,
    notify_approach,
    notify_board,
    notify_alight,
    notify_arrived_school,
    notify_delay,
    sms_fallback,
    position_retention_days,
    photo_retention_days,
    student_login_enabled,
    student_self_absence,
    work_order_approval_paise,
    default_service_interval_days,
    default_service_interval_km,
    version,
    updated_at
)
VALUES (
    app_tenant(),
    @approach_minutes::smallint,
    @delay_alert_minutes::smallint,
    @speed_limit_kmph::smallint,
    @school_days::smallint[],
    @notify_trip_started::boolean,
    @notify_approaching::boolean,
    @notify_boarded::boolean,
    @notify_alighted::boolean,
    @notify_arrived_school::boolean,
    @notify_delay::boolean,
    @sms_fallback::boolean,
    @position_retention_days::smallint,
    @photo_retention_days::smallint,
    @student_login_enabled::boolean,
    @student_self_absence::boolean,
    @work_order_approval_paise::bigint,
    @default_service_interval_days::int,
    @default_service_interval_km::int,
    @next_version::int,
    now()
)
ON CONFLICT (tenant_id) DO UPDATE
SET approach_minutes = excluded.approach_minutes,
    delay_alert_minutes = excluded.delay_alert_minutes,
    speed_limit_kmph = excluded.speed_limit_kmph,
    school_days = excluded.school_days,
    notify_trip_started = excluded.notify_trip_started,
    notify_approach = excluded.notify_approach,
    notify_board = excluded.notify_board,
    notify_alight = excluded.notify_alight,
    notify_arrived_school = excluded.notify_arrived_school,
    notify_delay = excluded.notify_delay,
    sms_fallback = excluded.sms_fallback,
    position_retention_days = excluded.position_retention_days,
    photo_retention_days = excluded.photo_retention_days,
    student_login_enabled = excluded.student_login_enabled,
    student_self_absence = excluded.student_self_absence,
    work_order_approval_paise = excluded.work_order_approval_paise,
    default_service_interval_days = excluded.default_service_interval_days,
    default_service_interval_km = excluded.default_service_interval_km,
    version = tenant_settings.version + 1,
    updated_at = now()
WHERE tenant_settings.version = @expected_version::int
RETURNING version,
          approach_minutes,
          delay_alert_minutes,
          speed_limit_kmph,
          school_days,
          notify_trip_started,
          notify_approach AS notify_approaching,
          notify_board AS notify_boarded,
          notify_alight AS notify_alighted,
          notify_arrived_school,
          notify_delay,
          sms_fallback,
          position_retention_days,
          photo_retention_days,
          live_location,
          photo_on_tap,
          student_login_enabled,
          student_self_absence,
          work_order_approval_paise,
          default_service_interval_days,
          default_service_interval_km;

-- name: ShortenPhotoRetention :execrows
-- Portal → PATCH /school/settings: shorten expiry of existing boarding/incident photos when photo_retention_days decreases.
UPDATE files
SET expires_at = LEAST(expires_at, created_at + make_interval(days => @days::int))
WHERE kind IN ('boarding_photo', 'incident_photo')
  AND deleted_at IS NULL
  AND (expires_at IS NULL OR expires_at > created_at + make_interval(days => @days::int));
