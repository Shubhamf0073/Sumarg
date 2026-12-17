-- name: ListAbsences :many
-- Portal → Absences (M6.1): standing absences on from … to (IST dates), by date then id, paged by (on_date, id)
-- after the last row (limit+1); a campus user only their campus's students.
SELECT a.id, a.on_date, a.direction, a.reason, a.created_at, s.id AS student_id, s.name AS student_name,
       s.class_name, s.section, tr.id AS to_route_id, tr.code AS to_route_code, fr.id AS from_route_id,
       fr.code AS from_route_code, g.name AS marked_by
FROM absences a
JOIN students s       ON s.tenant_id = a.tenant_id AND s.id = a.student_id
LEFT JOIN routes tr   ON tr.tenant_id = s.tenant_id AND tr.id = s.to_route_id
LEFT JOIN routes fr   ON fr.tenant_id = s.tenant_id AND fr.id = s.from_route_id
LEFT JOIN guardians g ON g.tenant_id = a.tenant_id AND g.id = a.guardian_id
WHERE a.cancelled_at IS NULL AND a.on_date BETWEEN @from_date::date AND @to_date::date
  AND (a.on_date, a.id) > (@after_date::date, @after_id::bigint)
  AND (sqlc.narg(scope)::bigint IS NULL OR s.campus_id = sqlc.narg(scope)::bigint)
ORDER BY a.on_date, a.id
LIMIT @lim::int;

-- name: TodayIST :one
-- Portal → Absences: the database's IST date (the default range).
SELECT (now() AT TIME ZONE 'Asia/Kolkata')::date AS today;
