-- Parent requests in the portal (M6.1; docs/05 §8). A campus user sees only their campus's students' requests.

-- name: ListRequests :many
-- Portal → Requests: newest first, paged by id (before; limit+1); status 'open', 'handled' (approved/rejected/
-- closed) or 'all'.
SELECT q.id, q.kind, q.details, q.status, q.created_at, q.handled_at, q.response, hu.name AS handled_by,
       s.id AS student_id, s.name AS student_name, s.class_name, s.section,
       g.id AS guardian_id, g.name AS guardian_name, g.mobile AS guardian_mobile
FROM requests q
JOIN students s    ON s.tenant_id = q.tenant_id AND s.id = q.student_id
JOIN guardians g   ON g.tenant_id = q.tenant_id AND g.id = q.guardian_id
LEFT JOIN users hu ON hu.tenant_id = q.tenant_id AND hu.id = q.handled_by
WHERE CASE @status::text WHEN 'open' THEN q.status = 'open'
                         WHEN 'handled' THEN q.status <> 'open' ELSE true END
  AND (sqlc.narg(before)::bigint IS NULL OR q.id < sqlc.narg(before)::bigint)
  AND (sqlc.narg(scope)::bigint IS NULL OR s.campus_id = sqlc.narg(scope)::bigint)
ORDER BY q.id DESC
LIMIT @lim::int;

-- name: HandleRequest :one
-- Portal → approve / reject: an open request of the caller's scope → approved/rejected (no row: out of scope or not
-- open; RequestExists tells which).
UPDATE requests q
SET status = @status::text, handled_by = @user_id::bigint, handled_at = now(), response = nullif(@response::text, '')
FROM students s
WHERE q.id = @id::bigint AND q.status = 'open'
  AND s.tenant_id = q.tenant_id AND s.id = q.student_id
  AND (sqlc.narg(scope)::bigint IS NULL OR s.campus_id = sqlc.narg(scope)::bigint)
RETURNING q.id, q.kind, q.student_id;

-- name: RequestExists :one
-- Portal → approve / reject after no row: whether the request is in the caller's scope (→ 409 request_handled)
-- or not (→ 404).
SELECT EXISTS (SELECT 1 FROM requests q
               JOIN students s ON s.tenant_id = q.tenant_id AND s.id = q.student_id
               WHERE q.id = @id::bigint
                 AND (sqlc.narg(scope)::bigint IS NULL OR s.campus_id = sqlc.narg(scope)::bigint))::boolean;

-- name: QueueRequestUpdate :execrows
-- Portal → approve / reject, same tx: one 'request_update' push to every active guardian of the child (English
-- here; the sender renders gu/hi from data). Only the child's first name; the staff's response stays in the app.
INSERT INTO notifications (tenant_id, guardian_id, event, channel, title, body, data, dedupe_key)
SELECT q.tenant_id, sg.guardian_id, 'request_update', 'push',
       CASE q.status WHEN 'approved' THEN 'Request approved' ELSE 'Request declined' END,
       'The school ' || CASE q.status WHEN 'approved' THEN 'approved' ELSE 'declined' END || ' the '
         || CASE q.kind WHEN 'stop_change' THEN 'stop change' WHEN 'pickup_person' THEN 'pickup person'
                        WHEN 'contact' THEN 'contact change' ELSE '' END
         || CASE q.kind WHEN 'other' THEN 'request' ELSE ' request' END
         || ' for ' || split_part(s.name, ' ', 1) || '.',
       jsonb_build_object('screen', 'requests', 'student_id', s.id, 'first_name', split_part(s.name, ' ', 1),
                          'kind', q.kind, 'decision', q.status, 'at', q.handled_at),
       'request_update:' || q.id || ':' || sg.guardian_id
FROM requests q
JOIN students s ON s.tenant_id = q.tenant_id AND s.id = q.student_id
JOIN student_guardians sg ON sg.tenant_id = q.tenant_id AND sg.student_id = q.student_id AND sg.is_active
WHERE q.id = @id::bigint
ON CONFLICT (tenant_id, dedupe_key) DO NOTHING;
