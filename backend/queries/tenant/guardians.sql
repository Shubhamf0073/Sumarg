-- School portal: Guardians and a student's guardians / pickup permissions (docs/04 "School portal", docs/05 §2).
-- RLS limits every query to the session's school; the scope parameter is the campus-scoped user's own campus
-- (null = all campuses), never a tenant filter. A guardian is in a campus user's scope while currently linked to a
-- student of their campus. Unlinked = student_guardians.is_active false (sf_app has no DELETE).

-- name: ListGuardians :many
-- Guardians list, paged by id (limit+1). q = name contains or mobile prefix. children = current links in scope.
SELECT g.id, g.name, g.mobile, g.language, g.app_enabled, g.version, g.created_at,
       (SELECT count(*) FROM student_guardians sg
        JOIN students st ON st.tenant_id = sg.tenant_id AND st.id = sg.student_id
        WHERE sg.tenant_id = g.tenant_id AND sg.guardian_id = g.id AND sg.is_active
          AND (sqlc.narg(scope)::bigint IS NULL OR st.campus_id = sqlc.narg(scope)::bigint))::int AS children
FROM guardians g
WHERE g.id > @after::bigint
  AND (sqlc.narg(scope)::bigint IS NULL
       OR EXISTS (SELECT 1 FROM student_guardians sg
                  JOIN students st ON st.tenant_id = sg.tenant_id AND st.id = sg.student_id
                  WHERE sg.tenant_id = g.tenant_id AND sg.guardian_id = g.id AND sg.is_active
                    AND st.campus_id = sqlc.narg(scope)::bigint))
  AND (sqlc.narg(q)::text IS NULL OR g.name ILIKE '%' || sqlc.narg(q)::text || '%'
       OR g.mobile LIKE sqlc.narg(q)::text || '%')
ORDER BY g.id
LIMIT @lim::int;

-- name: GetGuardian :one
-- Guardian detail / edit form. No row = not this school's, or out of the user's scope (→ 404).
SELECT g.id, g.name, g.mobile, g.language, g.app_enabled, g.version, g.created_at
FROM guardians g
WHERE g.id = @id
  AND (sqlc.narg(scope)::bigint IS NULL
       OR EXISTS (SELECT 1 FROM student_guardians sg
                  JOIN students st ON st.tenant_id = sg.tenant_id AND st.id = sg.student_id
                  WHERE sg.tenant_id = g.tenant_id AND sg.guardian_id = g.id AND sg.is_active
                    AND st.campus_id = sqlc.narg(scope)::bigint));

-- name: GuardianChildren :many
-- Guardian detail → their children (current links, in scope), by name.
SELECT st.id AS student_id, st.name, st.admission_no, sg.relation, sg.is_primary, sg.can_pickup
FROM student_guardians sg
JOIN students st ON st.tenant_id = sg.tenant_id AND st.id = sg.student_id
WHERE sg.guardian_id = @guardian_id AND sg.is_active
  AND (sqlc.narg(scope)::bigint IS NULL OR st.campus_id = sqlc.narg(scope)::bigint)
ORDER BY st.name, st.id;

-- name: GuardianLinkedElsewhere :one
-- Edit guardian → does a campus user's guardian also have a current link to a student of another campus? Then only
-- a school-wide user may change their login (mobile, app access): otherwise a campus user could link any guardian by
-- mobile, move the mobile to their own and sign in as them.
SELECT EXISTS (SELECT 1 FROM student_guardians sg
               JOIN students st ON st.tenant_id = sg.tenant_id AND st.id = sg.student_id
               WHERE sg.guardian_id = @guardian_id AND sg.is_active AND st.campus_id <> @scope::bigint)::boolean;

-- name: UpdateGuardian :one
-- Edit guardian, conditional on the version the form was loaded with. No row = gone or changed meanwhile, or (scope
-- set) the login would change while the guardian is linked on another campus — the same rule as
-- GuardianLinkedElsewhere, repeated here so a link made meanwhile can't slip past it. A taken mobile → unique
-- violation (409 duplicate).
UPDATE guardians g
SET name = @name, mobile = @mobile, language = @language, app_enabled = @app_enabled, version = version + 1
WHERE g.id = @id AND g.version = @version
  AND (sqlc.narg(scope)::bigint IS NULL
       OR (g.mobile = @mobile AND g.app_enabled = @app_enabled)
       OR NOT EXISTS (SELECT 1 FROM student_guardians sg
                      JOIN students st ON st.tenant_id = sg.tenant_id AND st.id = sg.student_id
                      WHERE sg.tenant_id = g.tenant_id AND sg.guardian_id = g.id AND sg.is_active
                        AND st.campus_id <> sqlc.narg(scope)::bigint))
RETURNING id, name, mobile, language, app_enabled, version, created_at;

-- name: EndGuardianSessions :execrows
-- Edit guardian → a new mobile or the app switched off ends their parent-app sessions in the same transaction.
UPDATE sessions SET revoked_at = now() WHERE guardian_id = @guardian_id AND revoked_at IS NULL;

-- name: LockStudentForGuardians :one
-- Student → set guardians: serialises two saves of the same student's guardians. FOR NO KEY UPDATE, so rows that
-- reference the student (boardings, cards) are not held up. No row = not this school's or out of scope (→ 404).
SELECT id, name, admission_no
FROM students
WHERE id = @id
  AND (sqlc.narg(scope)::bigint IS NULL OR campus_id = sqlc.narg(scope)::bigint)
FOR NO KEY UPDATE;

-- name: StudentGuardians :many
-- Student → guardians: the current links, primary first.
SELECT g.id, g.name, g.mobile, g.language, g.app_enabled, sg.relation, sg.is_primary, sg.can_pickup
FROM student_guardians sg
JOIN guardians g ON g.tenant_id = sg.tenant_id AND g.id = sg.guardian_id
WHERE sg.student_id = @student_id AND sg.is_active
ORDER BY sg.is_primary DESC, g.name, g.id;

-- name: KnownGuardians :many
-- Student → set guardians, before linking: the school's guardians with these mobiles, and whether each is already a
-- current guardian of this student. A known mobile not yet linked whose stored name differs from the typed one
-- needs link_existing (409 guardian_exists), so a typo matching another family's number isn't linked silently.
SELECT g.mobile, g.name,
       EXISTS (SELECT 1 FROM student_guardians sg
               WHERE sg.tenant_id = g.tenant_id AND sg.guardian_id = g.id AND sg.student_id = @student_id
                 AND sg.is_active)::boolean AS linked
FROM guardians g
WHERE g.mobile = ANY (@mobiles::text[]);

-- name: CreateGuardianIfNew :many
-- Student → set guardians: a mobile the school doesn't have yet becomes a guardian. No row = the mobile is taken
-- (then GuardianByMobile links the stored one as it is).
INSERT INTO guardians (tenant_id, name, mobile, language)
VALUES (app_tenant(), @name, @mobile, @language)
ON CONFLICT (tenant_id, mobile) DO NOTHING
RETURNING id;

-- name: GuardianByMobile :one
-- Student → set guardians: the school's guardian with this mobile.
SELECT id FROM guardians WHERE mobile = @mobile;

-- name: ResetStudentGuardians :exec
-- Student → set guardians, step 1: clear every primary flag and unlink the guardians left out (keep = the ids the
-- save keeps), so step 2 can set the new primary without tripping the one-primary index.
UPDATE student_guardians
SET is_primary = false, is_active = is_active AND guardian_id = ANY (@keep::bigint[])
WHERE student_id = @student_id AND (is_primary OR is_active);

-- name: UpsertStudentGuardian :exec
-- Student → set guardians, step 2: link (or relink) one guardian with its relation and pickup permission.
INSERT INTO student_guardians (tenant_id, student_id, guardian_id, relation, is_primary, can_pickup)
VALUES (app_tenant(), @student_id, @guardian_id, @relation, @is_primary, @can_pickup)
ON CONFLICT (tenant_id, student_id, guardian_id)
DO UPDATE SET relation = EXCLUDED.relation, is_primary = EXCLUDED.is_primary, can_pickup = EXCLUDED.can_pickup,
              is_active = true;

-- name: QueueInviteSMS :execrows
-- Portal → invite a guardian: the invite SMS the worker sends (school name + code, docs/15 §5). One per guardian
-- per IST day: a second invite the same day is a no-op (0 rows), so a double click or a retry costs no SMS.
INSERT INTO notifications (tenant_id, guardian_id, event, channel, title, body, dedupe_key)
VALUES (app_tenant(), @guardian_id, 'invite', 'sms', '', '',
        'invite:' || @guardian_id::bigint || ':' || to_char(now() AT TIME ZONE 'Asia/Kolkata', 'YYYY-MM-DD'))
ON CONFLICT (tenant_id, dedupe_key) DO NOTHING;
