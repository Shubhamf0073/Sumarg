-- School portal: Settings → Calendar (school days + holidays; docs/04 "School portal", docs/05 §1). RLS limits every
-- query to the session's school. Holidays are school-wide (no campus scope). "Today" is the IST date.

-- name: GetSchoolDays :one
-- Calendar page: the school's weekdays with trips. No row = a school without settings (the trip job skips it).
SELECT school_days FROM tenant_settings;

-- name: LockSchoolCalendar :one
-- Holiday add / weekdays save: locks the school's settings row, which the trip job holds FOR SHARE while it creates
-- the day's trips (reading holidays only once it holds the lock) — so a holiday added for today either waits for
-- the job and cancels what it made, or commits first and the job sees it.
SELECT school_days FROM tenant_settings FOR UPDATE;

-- name: SetSchoolDays :one
-- Calendar → save weekdays (inserts version 1 on first row; bumps version on update to stay in sync with /settings).
INSERT INTO tenant_settings (tenant_id, school_days, version, updated_at)
VALUES (app_tenant(), @school_days::smallint[], 1, now())
ON CONFLICT (tenant_id) DO UPDATE
SET school_days = EXCLUDED.school_days,
    version = tenant_settings.version + 1,
    updated_at = now()
RETURNING school_days;

-- name: ListUpcomingHolidays :many
-- Calendar page: holidays from today on, by date (at most one per day, ≤ 401 days ahead; the cap is a backstop).
SELECT id, on_date, name
FROM holidays
WHERE deleted_at IS NULL AND on_date >= (now() AT TIME ZONE 'Asia/Kolkata')::date
ORDER BY on_date
LIMIT 500;

-- name: CreateHoliday :one
-- Calendar → add holiday. No row = the date is before today or more than 400 days ahead (→ 422); the date already
-- a holiday → unique violation holidays_one_per_day (→ 409).
INSERT INTO holidays (tenant_id, on_date, name, created_by)
SELECT app_tenant(), @on_date::date, @name::text, @created_by::bigint
WHERE @on_date::date BETWEEN (now() AT TIME ZONE 'Asia/Kolkata')::date
                         AND (now() AT TIME ZONE 'Asia/Kolkata')::date + 400
RETURNING id, on_date, name;

-- name: CancelTripsForHoliday :many
-- Calendar → add holiday: that day's trips that haven't started are cancelled (today's from the job, or trips added
-- by hand for that day); their ids go to QueueTripCancelled.
UPDATE trips SET status = 'cancelled', cancel_reason = 'holiday', version = version + 1
WHERE service_date = @on_date::date AND status = 'scheduled'
RETURNING id;

-- name: RemoveHoliday :one
-- Calendar → remove holiday (row kept). No row = unknown, another school's or already removed (→ 404).
UPDATE holidays SET deleted_at = now(), deleted_by = @deleted_by::bigint
WHERE id = @id::bigint AND deleted_at IS NULL
RETURNING id, on_date, name;
