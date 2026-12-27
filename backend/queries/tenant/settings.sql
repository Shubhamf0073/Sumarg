-- School portal: Settings (M8R.33, docs/04). RLS limits every query to the session's tenant.

-- name: GetTenantSettings :one
-- Portal → Settings screen (read-only). Missing row falls back to defaults.
SELECT coalesce((SELECT live_location FROM tenant_settings), false)::boolean AS live_location,
       coalesce((SELECT photo_on_tap FROM tenant_settings), false)::boolean AS photo_on_tap,
       coalesce((SELECT student_login_enabled FROM tenant_settings), false)::boolean AS student_login_enabled,
       coalesce((SELECT student_self_absence FROM tenant_settings), false)::boolean AS student_self_absence;

-- name: LockTenantSettings :one
-- Portal → PATCH /school/settings: lock the settings row before updating so session revocation is consistent.
SELECT student_login_enabled, student_self_absence
FROM tenant_settings
FOR UPDATE;

-- name: UpdateStudentLoginSettings :one
-- Portal → PATCH /school/settings: updates student login and self-absence toggles.
INSERT INTO tenant_settings (tenant_id, student_login_enabled, student_self_absence, updated_at)
VALUES (app_tenant(), @student_login_enabled::boolean, @student_self_absence::boolean, now())
ON CONFLICT (tenant_id) DO UPDATE
SET student_login_enabled = excluded.student_login_enabled,
    student_self_absence = excluded.student_self_absence,
    updated_at = now()
RETURNING live_location, photo_on_tap, student_login_enabled, student_self_absence;
