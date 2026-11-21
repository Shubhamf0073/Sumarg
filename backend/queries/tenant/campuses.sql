-- School portal: Settings → Campuses (docs/04 "School portal", docs/05 §2). RLS limits every query to the session's
-- school; the scope parameter is the campus-scoped user's own campus (null = all campuses), never a tenant filter.

-- name: ListCampuses :many
-- Campuses list, paged by id (limit+1).
SELECT *
FROM campuses
WHERE id > @after::bigint
  AND (sqlc.narg(scope)::bigint IS NULL OR id = sqlc.narg(scope)::bigint)
ORDER BY id
LIMIT @lim::int;

-- name: GetCampus :one
-- Campus detail / edit form. No row = not this school's, or out of the user's scope (→ 404).
SELECT *
FROM campuses
WHERE id = @id
  AND (sqlc.narg(scope)::bigint IS NULL OR id = sqlc.narg(scope)::bigint);

-- name: CreateCampus :one
-- Add campus.
INSERT INTO campuses (tenant_id, code, name, address, lat, lon, geofence_m)
VALUES (app_tenant(), @code, @name, @address, @lat, @lon, @geofence_m)
RETURNING *;

-- name: UpdateCampus :one
-- Edit campus, conditional on the version the form was loaded with. No row = gone or changed meanwhile.
UPDATE campuses
SET code = @code, name = @name, address = @address, lat = @lat, lon = @lon, geofence_m = @geofence_m,
    is_active = @is_active, version = version + 1
WHERE id = @id AND version = @version
RETURNING *;

-- name: CampusInUse :one
-- Deactivate campus: refused while anything active is on it. Runs after UpdateCampus in the same tx (the campus
-- row is then locked); an insert racing it on another connection isn't seen — acceptable for a rare admin action.
SELECT EXISTS (SELECT 1 FROM users    WHERE campus_id = @campus_id::bigint AND is_active)
    OR EXISTS (SELECT 1 FROM vehicles WHERE campus_id = @campus_id::bigint AND status = 'active')
    OR EXISTS (SELECT 1 FROM routes   WHERE campus_id = @campus_id::bigint AND is_active)
    OR EXISTS (SELECT 1 FROM students WHERE campus_id = @campus_id::bigint AND status = 'active') AS in_use;

-- name: LockCampusActive :one
-- Before a row is put on a campus (vehicles, users, routes, students): FOR SHARE conflicts with UpdateCampus's row
-- lock, so a deactivation racing the write either waits and then sees the new row in CampusInUse, or commits first
-- and this reads is_active = false. No row = not this school's campus.
SELECT is_active
FROM campuses
WHERE id = @id
FOR SHARE;
