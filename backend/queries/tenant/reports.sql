-- Portal reports, student data export and audit trail (M6.2; docs/04 "School portal", docs/05 §2, docs/07 §3).
-- Every query runs under RLS (the session's school). scope is a campus-scoped user's campus (null = all campuses):
-- boardings and trips by the route's campus; alerts and incidents as the inbox (the trip's route, else the bus).
-- Times are IST text for the CSV ('' when not set); from_at/until_at are the IST day bounds (from 00:00 … the day after to); lim is the row cap + 1 (over the cap → 422 report_too_large).

-- name: ReportRouteInScope :one
-- Reports → route filter: the route of the caller's scope (no row → 404).
SELECT id FROM routes
WHERE id = @id::bigint AND (sqlc.narg(scope)::bigint IS NULL OR campus_id = sqlc.narg(scope)::bigint);

-- name: ReportBoardings :many
-- Reports → boardings.csv: every board/alight on trips dated from … to (voids included), by date, route, time.
SELECT t.service_date::text AS day, r.code AS route, r.direction, t.id AS trip_id, s.admission_no,
       s.name AS student, s.class_name, s.section, b.kind, b.method,
       to_char(b.at AT TIME ZONE 'Asia/Kolkata', 'YYYY-MM-DD HH24:MI:SS')::text AS at,
       st.name AS stop,
       coalesce(to_char(b.voided_at AT TIME ZONE 'Asia/Kolkata', 'YYYY-MM-DD HH24:MI:SS'), '')::text AS voided_at, b.void_reason
FROM boardings b
JOIN trips t     ON t.tenant_id = b.tenant_id AND t.id = b.trip_id
JOIN routes r    ON r.tenant_id = t.tenant_id AND r.id = t.route_id
JOIN students s  ON s.tenant_id = b.tenant_id AND s.id = b.student_id
LEFT JOIN stops st ON st.tenant_id = b.tenant_id AND st.id = b.stop_id
WHERE t.service_date BETWEEN @from_date::date AND @to_date::date
  AND (sqlc.narg(route)::bigint IS NULL OR t.route_id = sqlc.narg(route)::bigint)
  AND (sqlc.narg(scope)::bigint IS NULL OR r.campus_id = sqlc.narg(scope)::bigint)
ORDER BY t.service_date, r.code, b.at, b.id
LIMIT @lim::int;

-- name: ReportTrips :many
-- Reports → trips.csv: trips dated from … to, with crew names and the children boarded (not voided).
SELECT t.service_date::text AS day, r.code AS route, r.direction, v.label AS bus, du.name AS driver,
       au.name AS attendant, t.status,
       coalesce(to_char(t.started_at AT TIME ZONE 'Asia/Kolkata', 'YYYY-MM-DD HH24:MI:SS'), '')::text AS started_at, t.started_by,
       coalesce(to_char(t.ended_at AT TIME ZONE 'Asia/Kolkata', 'YYYY-MM-DD HH24:MI:SS'), '')::text AS ended_at, t.ended_by,
       t.distance_m,
       (SELECT count(DISTINCT b.student_id) FROM boardings b
        WHERE b.tenant_id = t.tenant_id AND b.trip_id = t.id AND b.kind = 'board' AND b.voided_at IS NULL)::int
           AS boarded,
       t.cancel_reason
FROM trips t
JOIN routes r      ON r.tenant_id = t.tenant_id AND r.id = t.route_id
JOIN vehicles v    ON v.tenant_id = t.tenant_id AND v.id = t.vehicle_id
LEFT JOIN crew dc  ON dc.tenant_id = t.tenant_id AND dc.id = t.driver_crew_id
LEFT JOIN users du ON du.tenant_id = dc.tenant_id AND du.id = dc.user_id
LEFT JOIN crew ac  ON ac.tenant_id = t.tenant_id AND ac.id = t.attendant_crew_id
LEFT JOIN users au ON au.tenant_id = ac.tenant_id AND au.id = ac.user_id
WHERE t.service_date BETWEEN @from_date::date AND @to_date::date
  AND (sqlc.narg(route)::bigint IS NULL OR t.route_id = sqlc.narg(route)::bigint)
  AND (sqlc.narg(scope)::bigint IS NULL OR r.campus_id = sqlc.narg(scope)::bigint)
ORDER BY t.service_date, r.code, t.id
LIMIT @lim::int;

-- name: ReportAlerts :many
-- Reports → alerts.csv: alerts raised on IST days from … to, oldest first; minutes from raised to acknowledged.
SELECT a.id, to_char(a.at AT TIME ZONE 'Asia/Kolkata', 'YYYY-MM-DD HH24:MI:SS')::text AS at, a.kind, a.severity,
       a.status, v.label AS bus, r.code AS route, a.trip_id, a.source,
       coalesce(to_char(a.acknowledged_at AT TIME ZONE 'Asia/Kolkata', 'YYYY-MM-DD HH24:MI:SS'), '')::text AS acknowledged_at,
       coalesce(to_char(a.resolved_at AT TIME ZONE 'Asia/Kolkata', 'YYYY-MM-DD HH24:MI:SS'), '')::text AS resolved_at,
       coalesce(round(extract(epoch FROM a.acknowledged_at - a.at) / 60)::int::text, '')::text AS minutes_to_ack, a.resolution
FROM alerts a
LEFT JOIN vehicles v ON v.tenant_id = a.tenant_id AND v.id = a.vehicle_id
LEFT JOIN trips t    ON t.tenant_id = a.tenant_id AND t.id = a.trip_id
LEFT JOIN routes r   ON r.tenant_id = t.tenant_id AND r.id = t.route_id
WHERE a.at >= @from_at::timestamptz AND a.at < @until_at::timestamptz
  AND (sqlc.narg(route)::bigint IS NULL OR t.route_id = sqlc.narg(route)::bigint)
  AND (sqlc.narg(scope)::bigint IS NULL OR coalesce(r.campus_id, v.campus_id) = sqlc.narg(scope)::bigint)
ORDER BY a.at, a.id
LIMIT @lim::int;

-- name: ReportIncidents :many
-- Reports → incidents.csv: incidents filed on IST days from … to, oldest first.
SELECT i.id, to_char(i.at AT TIME ZONE 'Asia/Kolkata', 'YYYY-MM-DD HH24:MI:SS')::text AS at, i.kind, i.status,
       v.label AS bus, r.code AS route, i.trip_id, u.name AS reported_by, i.description,
       cardinality(i.photo_file_ids)::int AS photos, i.resolution
FROM incidents i
JOIN users u         ON u.tenant_id = i.tenant_id AND u.id = i.reported_by
LEFT JOIN vehicles v ON v.tenant_id = i.tenant_id AND v.id = i.vehicle_id
LEFT JOIN trips t    ON t.tenant_id = i.tenant_id AND t.id = i.trip_id
LEFT JOIN routes r   ON r.tenant_id = t.tenant_id AND r.id = t.route_id
WHERE i.at >= @from_at::timestamptz AND i.at < @until_at::timestamptz
  AND (sqlc.narg(route)::bigint IS NULL OR t.route_id = sqlc.narg(route)::bigint)
  AND (sqlc.narg(scope)::bigint IS NULL OR coalesce(r.campus_id, v.campus_id) = sqlc.narg(scope)::bigint)
ORDER BY i.at, i.id
LIMIT @lim::int;

-- name: ExportStudent :one
-- Students → export data: the student of the caller's scope, left ones too (no row → 404).
SELECT id, admission_no FROM students
WHERE id = @id::bigint AND (sqlc.narg(scope)::bigint IS NULL OR campus_id = sqlc.narg(scope)::bigint);

-- name: ExportStudentBoardings :many
-- Students → export data: every kept boarding of the child with its trip's times, oldest first.
SELECT t.service_date::text AS day, r.code AS route, r.direction, t.id AS trip_id, t.status AS trip_status,
       coalesce(to_char(t.started_at AT TIME ZONE 'Asia/Kolkata', 'YYYY-MM-DD HH24:MI:SS'), '')::text AS trip_started_at,
       coalesce(to_char(t.ended_at AT TIME ZONE 'Asia/Kolkata', 'YYYY-MM-DD HH24:MI:SS'), '')::text AS trip_ended_at,
       b.kind, b.method, to_char(b.at AT TIME ZONE 'Asia/Kolkata', 'YYYY-MM-DD HH24:MI:SS')::text AS at,
       st.name AS stop,
       coalesce(to_char(b.voided_at AT TIME ZONE 'Asia/Kolkata', 'YYYY-MM-DD HH24:MI:SS'), '')::text AS voided_at, b.void_reason
FROM boardings b
JOIN trips t       ON t.tenant_id = b.tenant_id AND t.id = b.trip_id
JOIN routes r      ON r.tenant_id = t.tenant_id AND r.id = t.route_id
LEFT JOIN stops st ON st.tenant_id = b.tenant_id AND st.id = b.stop_id
WHERE b.student_id = @student_id::bigint
ORDER BY b.at, b.id
LIMIT @lim::int;

-- name: ListAudit :many
-- Portal → Audit trail: newest first, paged by id (before; limit+1), exact filters; a campus user sees entries made
-- by users of their campus only (docs/05 §2).
SELECT a.id, a.at, a.user_id, u.name AS user_name, a.guardian_id, g.name AS guardian_name, a.platform_user_id,
       a.action, a.entity, a.entity_id, a.summary, a.changes
FROM audit_log a
LEFT JOIN users u     ON u.tenant_id = a.tenant_id AND u.id = a.user_id
LEFT JOIN guardians g ON g.tenant_id = a.tenant_id AND g.id = a.guardian_id
WHERE (sqlc.narg(before)::bigint IS NULL OR a.id < sqlc.narg(before)::bigint)
  AND (sqlc.narg(entity)::text IS NULL OR a.entity = sqlc.narg(entity)::text)
  AND (sqlc.narg(entity_id)::bigint IS NULL OR a.entity_id = sqlc.narg(entity_id)::bigint)
  AND (sqlc.narg(action)::text IS NULL OR a.action = sqlc.narg(action)::text)
  AND (sqlc.narg(scope)::bigint IS NULL OR u.campus_id = sqlc.narg(scope)::bigint)
ORDER BY a.id DESC
LIMIT @lim::int;
