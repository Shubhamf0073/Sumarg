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

-- name: ClearCampusRoutePaths :one
-- Campus moved (lat/lon changed): its routes' stored paths start or end at the old position. They are cleared and
-- recomputed on each route's next stops save. Every route of the campus gets a version bump, with a path or not: an
-- editor loaded before the move gets 409, and a stops save already computing from the old position waits on these
-- row locks and then fails its version check instead of storing a wrong path. Returns the routes that had a path.
WITH moved AS (
    UPDATE routes r
    SET polyline = NULL, distance_m = NULL, version = r.version + 1
    FROM routes o
    WHERE r.campus_id = @campus_id::bigint AND o.tenant_id = r.tenant_id AND o.id = r.id
    RETURNING o.polyline IS NOT NULL AS had_path
)
SELECT count(*) FILTER (WHERE had_path)::int AS paths_cleared FROM moved;
