-- School portal: Fleet → Crew (docs/04 "School portal", docs/05 §2). RLS limits every query to the session's school;
-- the scope parameter is the campus-scoped user's own campus (null = all campuses), never a tenant filter. A crew
-- record is on its user's campus. Secrets are never selected here.

-- name: ListCrew :many
-- Crew list: every driver/attendant user with their compliance record (if any), paged by user id (limit+1).
SELECT u.id AS user_id, u.campus_id, u.name, u.mobile, u.role, u.is_active AS user_active,
       c.id AS crew_id, c.kind, c.licence_no, c.licence_expiry, c.badge_no, c.police_verified_on,
       c.medical_checked_on, c.status, c.version, c.created_at
FROM users u
LEFT JOIN crew c ON c.tenant_id = u.tenant_id AND c.user_id = u.id
WHERE u.role IN ('driver', 'attendant')
  AND u.id > @after::bigint
  AND (sqlc.narg(scope)::bigint IS NULL OR u.campus_id = sqlc.narg(scope)::bigint)
ORDER BY u.id
LIMIT @lim::int;

-- name: GetCrew :one
-- Crew record detail / edit form. No row = not this school's, or its user is out of the user's scope (→ 404).
SELECT u.id AS user_id, u.campus_id, u.name, u.mobile, u.role, u.is_active AS user_active,
       c.id AS crew_id, c.kind, c.licence_no, c.licence_expiry, c.badge_no, c.police_verified_on,
       c.medical_checked_on, c.status, c.version, c.created_at
FROM crew c
JOIN users u ON u.tenant_id = c.tenant_id AND u.id = c.user_id
WHERE c.id = @id
  AND (sqlc.narg(scope)::bigint IS NULL OR u.campus_id = sqlc.narg(scope)::bigint);

-- name: LockCrewUser :one
-- Add crew record: the user it is for, locked FOR SHARE so a racing role change (users PATCH) serialises with the
-- insert and kind can't go stale. No row = not this school's or out of scope (→ 404).
SELECT role
FROM users
WHERE id = @id
  AND (sqlc.narg(scope)::bigint IS NULL OR campus_id = sqlc.narg(scope)::bigint)
FOR SHARE;

-- name: CreateCrew :one
-- Add crew record; kind is the user's role. A second record for the user → unique violation (409 duplicate).
INSERT INTO crew (tenant_id, user_id, kind, licence_no, licence_expiry, badge_no, police_verified_on,
                  medical_checked_on, status)
VALUES (app_tenant(), @user_id, @kind, sqlc.narg(licence_no), sqlc.narg(licence_expiry), sqlc.narg(badge_no),
        sqlc.narg(police_verified_on), sqlc.narg(medical_checked_on), @status)
RETURNING id;

-- name: UpdateCrew :one
-- Edit crew record, conditional on the version the form was loaded with. No row = gone or changed meanwhile. The
-- crew_driver_licence check is the backstop if the user became a driver meanwhile.
UPDATE crew
SET licence_no = sqlc.narg(licence_no), licence_expiry = sqlc.narg(licence_expiry), badge_no = sqlc.narg(badge_no),
    police_verified_on = sqlc.narg(police_verified_on), medical_checked_on = sqlc.narg(medical_checked_on),
    status = @status, version = version + 1
WHERE id = @id AND version = @version
RETURNING id;

-- name: SyncCrewKind :execrows
-- Edit user, driver ↔ attendant: the crew record's kind follows the role in the same tx (crew_driver_licence → 422).
UPDATE crew SET kind = @kind, version = version + 1
WHERE user_id = @user_id AND kind <> @kind;
