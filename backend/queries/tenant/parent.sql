-- Parent app queries (docs/04 §parent). Run inside db.InTenantReadOnly for the guardian's session.

-- name: MyChildren :many
-- Parent app → Home: the guardian's children (current links only) with today's routes. One statement for the whole screen.
SELECT st.id, st.name, st.class_name, st.section, st.to_route_id, st.from_route_id, st.to_stop_id, st.from_stop_id,
       sg.relation, sg.is_primary
FROM student_guardians sg
JOIN students st ON st.tenant_id = sg.tenant_id AND st.id = sg.student_id
WHERE sg.guardian_id = @guardian_id AND sg.is_active AND st.status = 'active'
ORDER BY st.name;

-- name: ParentHomeLegs :many
-- Parent app → Home (M5.1a): my active children (current links), one row per direction the child has a route for
-- (a child with none: one row, route columns null), with today's (IST) trip on that route, the child's latest
-- non-voided board/alight on it and whether the child is absent today for that direction.
WITH kids AS (
    SELECT st.id, st.name, st.class_name, st.section, st.to_route_id, st.to_stop_id, st.from_route_id, st.from_stop_id
    FROM student_guardians sg
    JOIN students st ON st.tenant_id = sg.tenant_id AND st.id = sg.student_id
    WHERE sg.guardian_id = @guardian_id::bigint AND sg.is_active AND st.status = 'active'
), legs AS (
    SELECT k.id AS student_id, 'to_school'::text AS direction, k.to_route_id AS route_id, k.to_stop_id AS stop_id
    FROM kids k WHERE k.to_route_id IS NOT NULL
    UNION ALL
    SELECT k.id, 'from_school'::text, k.from_route_id, k.from_stop_id
    FROM kids k WHERE k.from_route_id IS NOT NULL
)
SELECT k.id, k.name, k.class_name, k.section,
       l.direction, r.id AS route_id, r.code AS route_code, r.name AS route_name, r.planned_start,
       s.id AS stop_id, s.name AS stop_name, s.planned_offset_s AS stop_offset_s,
       t.id AS trip_id, t.status AS trip_status, t.started_at, t.ended_at,
       v.label AS bus_label, v.reg_no AS bus_reg_no,
       du.name AS driver_name,
       bd.at AS boarded_at, al.at AS alighted_at,
       EXISTS (SELECT 1 FROM absences a
               WHERE a.student_id = k.id AND a.cancelled_at IS NULL
                 AND a.on_date = (now() AT TIME ZONE 'Asia/Kolkata')::date
                 AND a.direction IN (l.direction, 'both')) AS absent
FROM kids k
LEFT JOIN legs l ON l.student_id = k.id
LEFT JOIN routes r ON r.id = l.route_id
LEFT JOIN stops s ON s.id = l.stop_id
LEFT JOIN trips t ON t.tenant_id = r.tenant_id AND t.route_id = r.id
                 AND t.service_date = (now() AT TIME ZONE 'Asia/Kolkata')::date
LEFT JOIN vehicles v ON v.tenant_id = r.tenant_id AND v.id = coalesce(t.vehicle_id, r.vehicle_id)
LEFT JOIN crew dc ON dc.tenant_id = r.tenant_id AND dc.status = 'active'
                 AND dc.id = CASE WHEN t.id IS NOT NULL THEN t.driver_crew_id ELSE r.driver_crew_id END
LEFT JOIN users du ON du.tenant_id = dc.tenant_id AND du.id = dc.user_id
LEFT JOIN boardings bd ON bd.tenant_id = t.tenant_id AND bd.id = (
    SELECT b.id FROM boardings b
    WHERE b.tenant_id = t.tenant_id AND b.trip_id = t.id AND b.student_id = k.id AND b.kind = 'board'
      AND b.voided_at IS NULL
    ORDER BY b.at DESC, b.id DESC LIMIT 1)
LEFT JOIN boardings al ON al.tenant_id = t.tenant_id AND al.id = (
    SELECT b.id FROM boardings b
    WHERE b.tenant_id = t.tenant_id AND b.trip_id = t.id AND b.student_id = k.id AND b.kind = 'alight'
      AND b.voided_at IS NULL
    ORDER BY b.at DESC, b.id DESC LIMIT 1)
ORDER BY k.name, k.id, l.direction DESC;

-- name: ParentAnnouncements :many
-- Parent app → Home (M5.1b): the announcements of the last 30 days I haven't read (announcement_reads), for the
-- whole school or for a campus/route of one of my active children; newest first, at most 20.
SELECT a.id, a.title, a.body, a.created_at
FROM announcements a
WHERE a.created_at > now() - interval '30 days'
  AND NOT EXISTS (SELECT 1 FROM announcement_reads ar
                  WHERE ar.tenant_id = a.tenant_id AND ar.guardian_id = @guardian_id::bigint AND ar.announcement_id = a.id)
  AND ((a.campus_id IS NULL AND a.route_id IS NULL)
       OR EXISTS (SELECT 1
                  FROM student_guardians sg
                  JOIN students st ON st.tenant_id = sg.tenant_id AND st.id = sg.student_id
                  WHERE sg.tenant_id = a.tenant_id AND sg.guardian_id = @guardian_id::bigint AND sg.is_active
                    AND st.status = 'active'
                    AND (a.route_id IN (st.to_route_id, st.from_route_id)
                         OR (a.route_id IS NULL AND a.campus_id = st.campus_id))))
ORDER BY a.created_at DESC, a.id DESC
LIMIT 20;

-- name: ParentChild :one
-- Parent app → Child card (M5.1a): my active child only (current link; no row → 404) with both routes and stops.
SELECT st.id, st.name, st.class_name, st.section,
       tr.id AS to_route_id, tr.code AS to_route_code, tr.name AS to_route_name, tr.planned_start AS to_planned_start,
       ts.id AS to_stop_id, ts.name AS to_stop_name, ts.lat AS to_stop_lat, ts.lon AS to_stop_lon,
       ts.planned_offset_s AS to_stop_offset_s,
       fr.id AS from_route_id, fr.code AS from_route_code, fr.name AS from_route_name,
       fr.planned_start AS from_planned_start,
       fs.id AS from_stop_id, fs.name AS from_stop_name, fs.lat AS from_stop_lat, fs.lon AS from_stop_lon,
       fs.planned_offset_s AS from_stop_offset_s
FROM students st
LEFT JOIN routes tr ON tr.tenant_id = st.tenant_id AND tr.id = st.to_route_id
LEFT JOIN stops ts ON ts.tenant_id = st.tenant_id AND ts.id = st.to_stop_id
LEFT JOIN routes fr ON fr.tenant_id = st.tenant_id AND fr.id = st.from_route_id
LEFT JOIN stops fs ON fs.tenant_id = st.tenant_id AND fs.id = st.from_stop_id
WHERE st.id = @id::bigint AND st.status = 'active'
  AND EXISTS (SELECT 1 FROM student_guardians sg
              WHERE sg.tenant_id = st.tenant_id AND sg.student_id = st.id
                AND sg.guardian_id = @guardian_id::bigint AND sg.is_active);

-- name: ParentChildGuardians :many
-- Parent app → Child card (M5.1a): the child's other linked guardians, names only (no mobiles). Called after
-- ParentChild has checked the child is mine.
SELECT g.name, sg.relation, sg.is_primary
FROM student_guardians sg
JOIN guardians g ON g.tenant_id = sg.tenant_id AND g.id = sg.guardian_id
WHERE sg.student_id = @student_id::bigint AND sg.is_active AND sg.guardian_id <> @guardian_id::bigint
ORDER BY sg.is_primary DESC, g.name;

-- name: ParentChildAbsences :many
-- Parent app → Child card (M5.1a): the child's absences not cancelled, today (IST) onwards. After ParentChild.
SELECT a.id, a.on_date, a.direction, a.reason
FROM absences a
WHERE a.student_id = @student_id::bigint AND a.cancelled_at IS NULL
  AND a.on_date >= (now() AT TIME ZONE 'Asia/Kolkata')::date
ORDER BY a.on_date, a.direction
LIMIT 100;

-- name: ParentChildBoardings :many
-- Parent app → Child card (M5.1a): the child's non-voided boardings of the last 14 days, newest first, at most 100;
-- has_photo = a photo still kept. After ParentChild.
SELECT b.id, b.trip_id, b.kind, b.at, b.method, s.name AS stop_name,
       EXISTS (SELECT 1 FROM files f
               WHERE f.tenant_id = b.tenant_id AND f.id = b.photo_file_id AND f.deleted_at IS NULL
                 AND (f.expires_at IS NULL OR f.expires_at > now())) AS has_photo
FROM boardings b
LEFT JOIN stops s ON s.tenant_id = b.tenant_id AND s.id = b.stop_id
WHERE b.student_id = @student_id::bigint AND b.voided_at IS NULL AND b.at > now() - interval '14 days'
ORDER BY b.at DESC, b.id DESC
LIMIT 100;

-- name: ParentTrip :one
-- Parent app → Trip timeline (M5.1a): a trip of the last 14 days (IST) on a route of one of my active children, or
-- one where my active child has a non-voided boarding — no row → 404.
SELECT t.id, t.service_date, t.status, t.started_at, t.ended_at,
       r.id AS route_id, r.code AS route_code, r.name AS route_name, r.direction, r.planned_start, r.polyline,
       v.label AS bus_label, v.reg_no
FROM trips t
JOIN routes r ON r.tenant_id = t.tenant_id AND r.id = t.route_id
JOIN vehicles v ON v.tenant_id = t.tenant_id AND v.id = t.vehicle_id
WHERE t.id = @id::bigint
  AND t.service_date >= (now() AT TIME ZONE 'Asia/Kolkata')::date - 14
  AND EXISTS (SELECT 1
              FROM student_guardians sg
              JOIN students st ON st.tenant_id = sg.tenant_id AND st.id = sg.student_id
              WHERE sg.tenant_id = t.tenant_id AND sg.guardian_id = @guardian_id::bigint AND sg.is_active
                AND st.status = 'active'
                AND (t.route_id IN (st.to_route_id, st.from_route_id)
                     OR EXISTS (SELECT 1 FROM boardings b
                                WHERE b.tenant_id = t.tenant_id AND b.trip_id = t.id AND b.student_id = st.id
                                  AND b.voided_at IS NULL)));

-- name: ParentTripStops :many
-- Parent app → Trip timeline (M5.1a): the trip's route's stops in order (active ones, and any it reached) with
-- arrival/departure. After ParentTrip.
SELECT s.id, s.seq, s.name, s.lat, s.lon, s.planned_offset_s, ts.arrived_at, ts.departed_at,
       COALESCE(ts.skipped, false)::boolean AS skipped
FROM trips t
JOIN stops s ON s.tenant_id = t.tenant_id AND s.route_id = t.route_id
LEFT JOIN trip_stops ts ON ts.tenant_id = t.tenant_id AND ts.trip_id = t.id AND ts.stop_id = s.id
WHERE t.id = @trip_id::bigint AND (s.is_active OR ts.stop_id IS NOT NULL)
ORDER BY s.seq;

-- name: ParentTripChildren :many
-- Parent app → Trip timeline (M5.1a): my active children on the trip (its route is theirs now, or they have a
-- non-voided boarding on it), one row per non-voided boarding (none: one row, boarding columns null). After ParentTrip.
SELECT st.id, st.name, t.route_id, st.to_route_id, st.to_stop_id, st.from_route_id, st.from_stop_id,
       b.id AS boarding_id, b.kind, b.at, b.stop_id AS boarding_stop_id, b.method,
       (b.id IS NOT NULL AND EXISTS (SELECT 1 FROM files f
                                     WHERE f.tenant_id = b.tenant_id AND f.id = b.photo_file_id
                                       AND f.deleted_at IS NULL
                                       AND (f.expires_at IS NULL OR f.expires_at > now())))::boolean AS has_photo
FROM trips t
JOIN student_guardians sg ON sg.tenant_id = t.tenant_id AND sg.guardian_id = @guardian_id::bigint AND sg.is_active
JOIN students st ON st.tenant_id = sg.tenant_id AND st.id = sg.student_id AND st.status = 'active'
LEFT JOIN boardings b ON b.tenant_id = t.tenant_id AND b.trip_id = t.id AND b.student_id = st.id
                     AND b.voided_at IS NULL
WHERE t.id = @trip_id::bigint
  AND (t.route_id IN (st.to_route_id, st.from_route_id) OR b.id IS NOT NULL)
ORDER BY st.name, st.id, b.at, b.id;

-- name: ParentBoardingPhoto :one
-- Parent app → Trip timeline photo (M5.1a): the boarding's photo file, only for my active child and while it is
-- kept — no row → 404.
SELECT f.storage_key, f.content_type
FROM boardings b
JOIN files f ON f.tenant_id = b.tenant_id AND f.id = b.photo_file_id
WHERE b.id = @id::bigint AND f.deleted_at IS NULL AND (f.expires_at IS NULL OR f.expires_at > now())
  AND EXISTS (SELECT 1
              FROM student_guardians sg
              JOIN students st ON st.tenant_id = sg.tenant_id AND st.id = sg.student_id
              WHERE sg.tenant_id = b.tenant_id AND sg.student_id = b.student_id
                AND sg.guardian_id = @guardian_id::bigint AND sg.is_active AND st.status = 'active');

-- name: ParentNotifications :many
-- Parent app → Notifications (M5.1a): my pushes of the last 30 days, newest first, paged by id (limit+1).
SELECT n.id, n.event, n.title, n.body, n.data, n.created_at
FROM notifications n
WHERE n.guardian_id = @guardian_id::bigint AND n.channel = 'push' AND n.created_at > now() - interval '30 days'
  AND (@after::bigint = 0 OR n.id < @after::bigint)
ORDER BY n.id DESC
LIMIT @lim::int;

-- name: ParentToday :one
-- Parent app → Home (M5.1a, M8R.34): today's date in IST, by the database's clock (the same one the other home
-- queries use), my app/push language (M5.1c), and count of push notifications received in the last 7 days.
SELECT (now() AT TIME ZONE 'Asia/Kolkata')::date AS today, g.language,
       (SELECT count(*)::int FROM notifications n
        WHERE n.tenant_id = g.tenant_id AND n.guardian_id = g.id AND n.channel = 'push'
          AND n.created_at > now() - interval '7 days') AS unread_notifications
FROM guardians g
WHERE g.id = @guardian_id;

-- name: ParentCampusStops :many
-- Parent app → new stop-change request (M5.1c picker): the stops my child may ask for, the same set
-- POST /parent/requests accepts (active stops on active routes of the child's campus); to school first, by route
-- code, in route order. After ParentRequestChild (scope).
SELECT r.direction, r.id AS route_id, r.code AS route_code, r.name AS route_name, s.id, s.name
FROM routes r
JOIN stops s ON s.tenant_id = r.tenant_id AND s.route_id = r.id
WHERE r.campus_id = @campus_id::bigint AND r.is_active AND s.is_active
ORDER BY r.direction = 'from_school', r.code, s.seq;
