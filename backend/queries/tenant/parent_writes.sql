-- name: ParentAbsenceChild :one
-- Parent app → mark absent: my active child (no row → 404), locked (NO KEY UPDATE: taps' FK locks still pass) so
-- two absences for the same day can't both pass the overlap check; the database's IST clock for the cutoff.
SELECT st.id, (now() AT TIME ZONE 'Asia/Kolkata')::timestamp AS now_ist
FROM students st
WHERE st.id = @student_id::bigint AND st.status = 'active'
  AND EXISTS (SELECT 1 FROM student_guardians sg
              WHERE sg.tenant_id = st.tenant_id AND sg.student_id = st.id
                AND sg.guardian_id = @guardian_id::bigint AND sg.is_active)
FOR NO KEY UPDATE OF st;

-- name: CreateAbsence :one
-- Parent app → mark absent: no row = an absence that overlaps it already stands (same direction, or either is
-- 'both') → 409 absence_exists. Called after ParentAbsenceChild (scope + lock).
INSERT INTO absences (tenant_id, student_id, on_date, direction, guardian_id, reason)
SELECT app_tenant(), @student_id::bigint, @on_date::date, @direction::text, @guardian_id::bigint, @reason::text
WHERE NOT EXISTS (SELECT 1 FROM absences a
                  WHERE a.student_id = @student_id::bigint AND a.on_date = @on_date::date AND a.cancelled_at IS NULL
                    AND (a.direction = @direction::text OR a.direction = 'both' OR @direction::text = 'both'))
RETURNING id, on_date, direction, reason;

-- name: QueueAbsenceAck :execrows
-- Parent app → mark absent, same tx: one 'absence_ack' push to every active guardian of the child, the one who
-- marked it included (human decision 2026-12-17). English text here; the sender renders the guardian's language
-- from data. Only this child's first name goes in it.
INSERT INTO notifications (tenant_id, guardian_id, event, channel, title, body, data, dedupe_key)
SELECT a.tenant_id, sg.guardian_id, 'absence_ack', 'push', 'Absence noted',
       'Noted: ' || split_part(s.name, ' ', 1)
         || CASE a.direction WHEN 'to_school' THEN ' won''t take the bus to school'
                             WHEN 'from_school' THEN ' won''t take the bus home'
                             ELSE ' won''t travel' END
         || ' on ' || to_char(a.on_date, 'FMDD Mon'),
       jsonb_build_object('screen', 'child', 'student_id', s.id, 'first_name', split_part(s.name, ' ', 1),
                          'service_date', a.on_date, 'direction', a.direction, 'at', a.created_at),
       'absence_ack:' || a.id || ':' || sg.guardian_id
FROM absences a
JOIN students s ON s.tenant_id = a.tenant_id AND s.id = a.student_id
JOIN student_guardians sg ON sg.tenant_id = a.tenant_id AND sg.student_id = a.student_id AND sg.is_active
WHERE a.id = @absence_id::bigint
ON CONFLICT (tenant_id, dedupe_key) DO NOTHING;

-- name: ParentAbsenceForCancel :one
-- Parent app → cancel an absence: a standing absence of my active child (no row → 404), locked; the database's
-- IST clock for the cutoff.
SELECT a.id, a.student_id, a.on_date, a.direction, (now() AT TIME ZONE 'Asia/Kolkata')::timestamp AS now_ist
FROM absences a
JOIN students st ON st.tenant_id = a.tenant_id AND st.id = a.student_id AND st.status = 'active'
WHERE a.id = @id::bigint AND a.cancelled_at IS NULL
  AND EXISTS (SELECT 1 FROM student_guardians sg
              WHERE sg.tenant_id = st.tenant_id AND sg.student_id = st.id
                AND sg.guardian_id = @guardian_id::bigint AND sg.is_active)
FOR UPDATE OF a;

-- name: CancelAbsence :execrows
-- Parent app → cancel an absence (row kept). Called after ParentAbsenceForCancel.
UPDATE absences SET cancelled_at = now() WHERE id = @id::bigint AND cancelled_at IS NULL;

-- name: ParentRequestChild :one
-- Parent app → new request: my active child (no row → 404) and its campus (a stop change must name one of its stops).
SELECT st.id, st.campus_id
FROM students st
WHERE st.id = @student_id::bigint AND st.status = 'active'
  AND EXISTS (SELECT 1 FROM student_guardians sg
              WHERE sg.tenant_id = st.tenant_id AND sg.student_id = st.id
                AND sg.guardian_id = @guardian_id::bigint AND sg.is_active);

-- name: ParentRequestStop :one
-- Parent app → new stop-change request: an active stop on an active route of the child's campus in that direction
-- (no row → 422).
SELECT s.id, s.name
FROM stops s
JOIN routes r ON r.tenant_id = s.tenant_id AND r.id = s.route_id
WHERE s.id = @stop_id::bigint AND s.is_active AND r.is_active
  AND r.campus_id = @campus_id::bigint AND r.direction = @direction::text;

-- name: CreateRequest :one
-- Parent app → new request: no row = the child already has an open request of this kind → 409 request_open.
INSERT INTO requests (tenant_id, student_id, guardian_id, kind, details)
VALUES (app_tenant(), @student_id::bigint, @guardian_id::bigint, @kind::text, @details::jsonb)
ON CONFLICT (tenant_id, student_id, kind) WHERE status = 'open' DO NOTHING
RETURNING id, status, created_at;

-- name: ParentRequests :many
-- Parent app → Requests: every request of the last 90 days for my active children, whichever guardian sent it
-- (co-parents see the open request that blocks theirs; human decision 2026-12-17), sender by name only; newest
-- first, at most 100.
SELECT r.id, r.student_id, st.name AS student_name, g.name AS sent_by, r.kind, r.details, r.status, r.response,
       r.created_at, r.handled_at
FROM requests r
JOIN students st ON st.tenant_id = r.tenant_id AND st.id = r.student_id AND st.status = 'active'
JOIN guardians g ON g.tenant_id = r.tenant_id AND g.id = r.guardian_id
WHERE r.created_at > now() - interval '90 days'
  AND EXISTS (SELECT 1 FROM student_guardians sg
              WHERE sg.tenant_id = r.tenant_id AND sg.student_id = r.student_id
                AND sg.guardian_id = @guardian_id::bigint AND sg.is_active)
ORDER BY r.created_at DESC, r.id DESC
LIMIT 100;

-- name: SetGuardianLanguage :one
-- Parent app → Settings → language: no row = already that language (nothing to change or audit).
UPDATE guardians g SET language = @language::text, version = g.version + 1
FROM guardians old
WHERE g.id = @guardian_id::bigint AND old.tenant_id = g.tenant_id AND old.id = g.id AND g.language <> @language::text
RETURNING old.language AS before;

-- name: MarkAnnouncementRead :one
-- Parent app → Home → an announcement seen: false = not one of mine (whole school, or a campus/route of one of my
-- active children) → 404; marking it again changes nothing.
WITH a AS (
    SELECT an.tenant_id, an.id
    FROM announcements an
    WHERE an.id = @id::bigint
      AND ((an.campus_id IS NULL AND an.route_id IS NULL)
           OR EXISTS (SELECT 1
                      FROM student_guardians sg
                      JOIN students st ON st.tenant_id = sg.tenant_id AND st.id = sg.student_id
                      WHERE sg.tenant_id = an.tenant_id AND sg.guardian_id = @guardian_id::bigint AND sg.is_active
                        AND st.status = 'active'
                        AND (an.route_id IN (st.to_route_id, st.from_route_id)
                             OR (an.route_id IS NULL AND an.campus_id = st.campus_id))))
), ins AS (
    INSERT INTO announcement_reads (tenant_id, guardian_id, announcement_id)
    SELECT a.tenant_id, @guardian_id::bigint, a.id FROM a
    ON CONFLICT (tenant_id, guardian_id, announcement_id) WHERE guardian_id IS NOT NULL DO NOTHING
    RETURNING 1
)
SELECT EXISTS (SELECT 1 FROM a) AS found;
