-- School portal: Students (docs/04 "School portal", docs/05 §2, docs/07 §3). RLS limits every query to the session's
-- school; the scope parameter is the campus-scoped user's own campus (null = all campuses), never a tenant filter.

-- name: ListStudents :many
-- Students list, paged by id (limit+1). q = name contains (trigram index) or admission no prefix; route = either
-- direction.
SELECT *
FROM students
WHERE id > @after::bigint
  AND (sqlc.narg(scope)::bigint IS NULL OR campus_id = sqlc.narg(scope)::bigint)
  AND (sqlc.narg(status)::text IS NULL OR status = sqlc.narg(status)::text)
  AND (sqlc.narg(route_id)::bigint IS NULL OR to_route_id = sqlc.narg(route_id)::bigint
       OR from_route_id = sqlc.narg(route_id)::bigint)
  AND (sqlc.narg(q)::text IS NULL OR name ILIKE '%' || sqlc.narg(q)::text || '%'
       OR admission_no LIKE upper(sqlc.narg(q)::text) || '%')
ORDER BY id
LIMIT @lim::int;

-- name: GetStudent :one
-- Student detail / edit form. No row = not this school's, or out of the user's scope (→ 404).
SELECT *
FROM students
WHERE id = @id
  AND (sqlc.narg(scope)::bigint IS NULL OR campus_id = sqlc.narg(scope)::bigint);

-- name: LockStudentRoute :one
-- Assign a student to a route: FOR SHARE so a racing route edit (campus, direction, deactivation) serialises with
-- the assignment. No row = not this school's or out of the user's scope (→ 404).
SELECT campus_id, direction, is_active
FROM routes
WHERE id = @id
  AND (sqlc.narg(scope)::bigint IS NULL OR campus_id = sqlc.narg(scope)::bigint)
FOR SHARE;

-- name: LockStudentStop :one
-- Assign a student to a stop: FOR SHARE conflicts with a stops save retiring it, which runs StopsInUse after locking
-- the route; so either the save sees this student (409 stop_in_use) or this waits and reads is_active = false.
-- No row = not a stop of that route (→ 422).
SELECT is_active
FROM stops
WHERE id = @id AND route_id = @route_id
FOR SHARE;

-- name: CreateStudent :one
-- Add student. A taken admission no or active login mobile → unique violation (409 duplicate). A left student's
-- left_on is the sent date or today, at most today (IST).
INSERT INTO students (tenant_id, campus_id, admission_no, name, class_name, section, transport, to_route_id,
                      to_stop_id, from_route_id, from_stop_id, special_needs_note, status, left_on,
                      mobile, app_access, language)
VALUES (app_tenant(), @campus_id, @admission_no, @name, @class_name, @section, @transport, sqlc.narg(to_route_id),
        sqlc.narg(to_stop_id), sqlc.narg(from_route_id), sqlc.narg(from_stop_id), sqlc.narg(special_needs_note),
        @status,
        CASE WHEN @status = 'left'
             THEN LEAST(COALESCE(sqlc.narg(left_on)::date, (now() AT TIME ZONE 'Asia/Kolkata')::date),
                        (now() AT TIME ZONE 'Asia/Kolkata')::date) END,
        sqlc.narg(mobile), @app_access, @language)
RETURNING *;

-- name: UpdateStudent :one
-- Edit student, conditional on the version the form was loaded with. No row = gone or changed meanwhile. left_on:
-- the sent date, else the stored one, else today (at most today, IST); null while active.
UPDATE students
SET campus_id = @campus_id, admission_no = @admission_no, name = @name, class_name = @class_name,
    section = @section, transport = @transport, to_route_id = sqlc.narg(to_route_id),
    to_stop_id = sqlc.narg(to_stop_id), from_route_id = sqlc.narg(from_route_id),
    from_stop_id = sqlc.narg(from_stop_id), special_needs_note = sqlc.narg(special_needs_note), status = @status,
    left_on = CASE WHEN @status = 'left'
                   THEN LEAST(COALESCE(sqlc.narg(left_on)::date, left_on, (now() AT TIME ZONE 'Asia/Kolkata')::date),
                              (now() AT TIME ZONE 'Asia/Kolkata')::date) END,
    mobile = sqlc.narg(mobile), app_access = @app_access, language = @language,
    version = version + 1
WHERE id = @id AND version = @version
RETURNING *;
