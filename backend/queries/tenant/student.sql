-- Student app queries (docs/04 /api/student/*, M8R.33). Run inside db.InTenant / InTenantReadOnly on sf_app.
-- Every query scopes strictly to @student_id from the session (out of scope → no row → 404).

-- name: StudentHomeProfile :one
-- Student app → Home (1 of 3): student profile, digital bus pass metadata, school settings, and server clock.
SELECT st.id, st.name, split_part(st.name, ' ', 1)::text AS first_name,
       st.admission_no, st.class_name, st.section,
       st.campus_id, c.name AS campus_name,
       st.transport, st.language,
       coalesce((SELECT right(rc.uid, 4)::text FROM rfid_cards rc
                 WHERE rc.tenant_id = st.tenant_id AND rc.student_id = st.id AND rc.revoked_at IS NULL
                 ORDER BY rc.issued_at DESC LIMIT 1), '')::text AS card_last4,
       coalesce(ts.student_self_absence, false)::boolean AS self_absence_enabled,
       coalesce(ts.live_location, false)::boolean AS live_location,
       (SELECT count(*)::int FROM notifications n
        WHERE n.tenant_id = st.tenant_id AND n.student_id = st.id AND n.channel = 'push'
          AND n.created_at > now() - interval '7 days') AS unread_notifications,
       (now() AT TIME ZONE 'Asia/Kolkata')::date AS today,
       now()::timestamptz AS server_time
FROM students st
JOIN campuses c ON c.tenant_id = st.tenant_id AND c.id = st.campus_id
LEFT JOIN tenant_settings ts ON ts.tenant_id = st.tenant_id
WHERE st.id = @student_id::bigint AND st.status = 'active';

-- name: StudentHomeLegs :many
-- Student app → Home (2 of 3): today's (IST) to_school / from_school legs for this student only.
WITH legs AS (
    SELECT 'to_school'::text AS direction, st.to_route_id AS route_id, st.to_stop_id AS stop_id
    FROM students st
    WHERE st.id = @student_id::bigint AND st.status = 'active' AND st.to_route_id IS NOT NULL
    UNION ALL
    SELECT 'from_school'::text, st.from_route_id, st.from_stop_id
    FROM students st
    WHERE st.id = @student_id::bigint AND st.status = 'active' AND st.from_route_id IS NOT NULL
)
SELECT l.direction, r.id AS route_id, r.code AS route_code, r.name AS route_name, r.planned_start,
       s.id AS stop_id, s.name AS stop_name, s.planned_offset_s AS stop_offset_s,
       t.id AS trip_id, t.status AS trip_status, t.started_at, t.ended_at,
       v.label AS bus_label, v.reg_no AS bus_reg_no,
       du.name AS driver_name,
       bd.at AS boarded_at, al.at AS alighted_at,
       EXISTS (SELECT 1 FROM absences a
               WHERE a.student_id = @student_id::bigint AND a.cancelled_at IS NULL
                 AND a.on_date = (now() AT TIME ZONE 'Asia/Kolkata')::date
                 AND a.direction IN (l.direction, 'both')) AS absent
FROM legs l
JOIN routes r ON r.id = l.route_id
LEFT JOIN stops s ON s.tenant_id = r.tenant_id AND s.id = l.stop_id
LEFT JOIN trips t ON t.tenant_id = r.tenant_id AND t.route_id = r.id
                 AND t.service_date = (now() AT TIME ZONE 'Asia/Kolkata')::date
LEFT JOIN vehicles v ON v.tenant_id = r.tenant_id AND v.id = coalesce(t.vehicle_id, r.vehicle_id)
LEFT JOIN crew dc ON dc.tenant_id = r.tenant_id AND dc.status = 'active'
                 AND dc.id = CASE WHEN t.id IS NOT NULL THEN t.driver_crew_id ELSE r.driver_crew_id END
LEFT JOIN users du ON du.tenant_id = dc.tenant_id AND du.id = dc.user_id
LEFT JOIN boardings bd ON bd.tenant_id = t.tenant_id AND bd.id = (
    SELECT b.id FROM boardings b
    WHERE b.tenant_id = t.tenant_id AND b.trip_id = t.id AND b.student_id = @student_id::bigint AND b.kind = 'board'
      AND b.voided_at IS NULL
    ORDER BY b.at DESC, b.id DESC LIMIT 1)
LEFT JOIN boardings al ON al.tenant_id = t.tenant_id AND al.id = (
    SELECT b.id FROM boardings b
    WHERE b.tenant_id = t.tenant_id AND b.trip_id = t.id AND b.student_id = @student_id::bigint AND b.kind = 'alight'
      AND b.voided_at IS NULL
    ORDER BY b.at DESC, b.id DESC LIMIT 1)
ORDER BY l.direction DESC;

-- name: StudentAnnouncements :many
-- Student app → Home (3 of 3): unread announcements of the last 30 days for the whole school, own campus, or own route.
SELECT a.id, a.title, a.body, a.created_at
FROM announcements a
WHERE a.created_at > now() - interval '30 days'
  AND NOT EXISTS (SELECT 1 FROM announcement_reads ar
                  WHERE ar.tenant_id = a.tenant_id AND ar.student_id = @student_id::bigint
                    AND ar.announcement_id = a.id)
  AND ((a.campus_id IS NULL AND a.route_id IS NULL)
       OR EXISTS (SELECT 1 FROM students st
                  WHERE st.tenant_id = a.tenant_id AND st.id = @student_id::bigint AND st.status = 'active'
                    AND (a.route_id IN (st.to_route_id, st.from_route_id)
                         OR (a.route_id IS NULL AND a.campus_id = st.campus_id))))
ORDER BY a.created_at DESC, a.id DESC
LIMIT 20;

-- name: StudentTrip :one
-- Student app → Trip timeline: a trip of the last 14 days (IST) on one of this student's own routes (else 404).
SELECT t.id, t.service_date, t.status, t.started_at, t.ended_at,
       r.id AS route_id, r.code AS route_code, r.name AS route_name, r.direction, r.planned_start, r.polyline,
       v.label AS bus_label, v.reg_no
FROM trips t
JOIN routes r ON r.tenant_id = t.tenant_id AND r.id = t.route_id
JOIN vehicles v ON v.tenant_id = t.tenant_id AND v.id = t.vehicle_id
WHERE t.id = @id::bigint
  AND t.service_date >= (now() AT TIME ZONE 'Asia/Kolkata')::date - 14
  AND EXISTS (SELECT 1 FROM students st
              WHERE st.tenant_id = t.tenant_id AND st.id = @student_id::bigint AND st.status = 'active'
                AND t.route_id IN (st.to_route_id, st.from_route_id));

-- name: StudentTripStops :many
-- Student app → Trip timeline: active stops (and any reached) on the trip's route in order. After StudentTrip.
SELECT s.id, s.seq, s.name, s.lat, s.lon, s.planned_offset_s, ts.arrived_at, ts.departed_at,
       COALESCE(ts.skipped, false)::boolean AS skipped
FROM trips t
JOIN stops s ON s.tenant_id = t.tenant_id AND s.route_id = t.route_id
LEFT JOIN trip_stops ts ON ts.tenant_id = t.tenant_id AND ts.trip_id = t.id AND ts.stop_id = s.id
WHERE t.id = @trip_id::bigint AND (s.is_active OR ts.stop_id IS NOT NULL)
ORDER BY s.seq;

-- name: StudentTripBoardings :many
-- Student app → Trip timeline: only this student's own non-voided boardings on the trip (never other riders).
SELECT b.id, b.kind, b.at, b.stop_id, b.method
FROM boardings b
WHERE b.trip_id = @trip_id::bigint AND b.student_id = @student_id::bigint AND b.voided_at IS NULL
ORDER BY b.at, b.id;

-- name: StudentAbsences :many
-- Student app → Absences: own standing absences from today (IST) onwards.
SELECT a.id, a.on_date, a.direction, a.reason, a.by_student, a.created_at
FROM absences a
WHERE a.student_id = @student_id::bigint AND a.cancelled_at IS NULL
  AND a.on_date >= (now() AT TIME ZONE 'Asia/Kolkata')::date
ORDER BY a.on_date, a.direction, a.id
LIMIT 100;

-- name: StudentForAbsence :one
-- Student app → mark absent: checks student_self_absence is enabled, locks the student row (NO KEY UPDATE)
-- so overlapping absences cannot race, and returns the IST clock for cutoff checks.
SELECT st.id, (now() AT TIME ZONE 'Asia/Kolkata')::timestamp AS now_ist
FROM students st
JOIN tenant_settings ts ON ts.tenant_id = st.tenant_id AND ts.student_self_absence = true
WHERE st.id = @student_id::bigint AND st.status = 'active'
FOR NO KEY UPDATE OF st;

-- name: CreateStudentAbsence :one
-- Student app → mark absent: no row = overlapping absence already stands → 409 absence_exists.
INSERT INTO absences (tenant_id, student_id, on_date, direction, by_student, reason)
SELECT app_tenant(), @student_id::bigint, @on_date::date, @direction::text, true, @reason::text
WHERE NOT EXISTS (SELECT 1 FROM absences a
                  WHERE a.student_id = @student_id::bigint AND a.on_date = @on_date::date AND a.cancelled_at IS NULL
                    AND (a.direction = @direction::text OR a.direction = 'both' OR @direction::text = 'both'))
RETURNING id, on_date, direction, reason, by_student, created_at;

-- name: QueueStudentAbsenceAck :execrows
-- Student app → mark absent, same tx: notifies every active linked guardian with app_enabled = true.
-- Dedupe prefix starts with s<student_id>; first name only on lock-screen pushes (Invariant 6).
INSERT INTO notifications (tenant_id, guardian_id, event, channel, title, body, data, dedupe_key)
SELECT a.tenant_id, sg.guardian_id, 'absence_ack', 'push', 'Absence noted',
       'Noted: ' || split_part(s.name, ' ', 1)
         || CASE a.direction WHEN 'to_school' THEN ' won''t take the bus to school'
                             WHEN 'from_school' THEN ' won''t take the bus home'
                             ELSE ' won''t travel' END
         || ' on ' || to_char(a.on_date, 'FMDD Mon') || ' (marked by student)',
       jsonb_build_object('screen', 'child', 'student_id', s.id, 'first_name', split_part(s.name, ' ', 1),
                          'service_date', a.on_date, 'direction', a.direction, 'by_student', true, 'at', a.created_at),
       's' || a.student_id || ':absence_ack:' || a.id || ':' || sg.guardian_id
FROM absences a
JOIN students s ON s.tenant_id = a.tenant_id AND s.id = a.student_id
JOIN student_guardians sg ON sg.tenant_id = a.tenant_id AND sg.student_id = a.student_id AND sg.is_active
JOIN guardians g ON g.tenant_id = sg.tenant_id AND g.id = sg.guardian_id AND g.app_enabled = true
WHERE a.id = @absence_id::bigint
ON CONFLICT (tenant_id, dedupe_key) DO NOTHING;

-- name: StudentAbsenceForCancel :one
-- Student app → cancel absence: locks this student's own standing absence. Caller checks by_student and cutoff.
SELECT a.id, a.student_id, a.on_date, a.direction, a.by_student,
       (now() AT TIME ZONE 'Asia/Kolkata')::timestamp AS now_ist
FROM absences a
WHERE a.id = @id::bigint AND a.student_id = @student_id::bigint AND a.cancelled_at IS NULL
FOR UPDATE OF a;

-- name: CancelStudentAbsence :execrows
-- Student app → cancel own student-marked absence (row kept).
UPDATE absences SET cancelled_at = now()
WHERE id = @id::bigint AND student_id = @student_id::bigint AND by_student = true AND cancelled_at IS NULL;

-- name: QueueStudentAbsenceCancelAck :execrows
-- Student app → cancel own absence, same tx: notifies every active linked guardian with app_enabled = true
-- so parents know the student is back on the bus roster.
INSERT INTO notifications (tenant_id, guardian_id, event, channel, title, body, data, dedupe_key)
SELECT a.tenant_id, sg.guardian_id, 'absence_ack', 'push', 'Absence cancelled',
       'Cancelled: ' || split_part(s.name, ' ', 1)
         || CASE a.direction WHEN 'to_school' THEN ' is back on the bus to school'
                             WHEN 'from_school' THEN ' is back on the bus home'
                             ELSE ' is back on the bus' END
         || ' on ' || to_char(a.on_date, 'FMDD Mon') || ' (marked by student)',
       jsonb_build_object('screen', 'child', 'student_id', s.id, 'first_name', split_part(s.name, ' ', 1),
                          'service_date', a.on_date, 'direction', a.direction,
                          'by_student', true, 'cancelled', true, 'at', coalesce(a.cancelled_at, now())),
       's' || a.student_id || ':absence_cancel:' || a.id || ':' || sg.guardian_id
FROM absences a
JOIN students s ON s.tenant_id = a.tenant_id AND s.id = a.student_id
JOIN student_guardians sg ON sg.tenant_id = a.tenant_id AND sg.student_id = a.student_id AND sg.is_active
JOIN guardians g ON g.tenant_id = sg.tenant_id AND g.id = sg.guardian_id AND g.app_enabled = true
WHERE a.id = @absence_id::bigint
ON CONFLICT (tenant_id, dedupe_key) DO NOTHING;

-- name: MarkStudentAnnouncementRead :one
-- Student app → mark announcement read: false = out of scope → 404.
WITH a AS (
    SELECT an.tenant_id, an.id
    FROM announcements an
    WHERE an.id = @id::bigint
      AND ((an.campus_id IS NULL AND an.route_id IS NULL)
           OR EXISTS (SELECT 1 FROM students st
                      WHERE st.tenant_id = an.tenant_id AND st.id = @student_id::bigint AND st.status = 'active'
                        AND (an.route_id IN (st.to_route_id, st.from_route_id)
                             OR (an.route_id IS NULL AND an.campus_id = st.campus_id))))
), ins AS (
    INSERT INTO announcement_reads (tenant_id, student_id, announcement_id)
    SELECT a.tenant_id, @student_id::bigint, a.id FROM a
    ON CONFLICT (tenant_id, student_id, announcement_id) WHERE student_id IS NOT NULL DO NOTHING
    RETURNING 1
)
SELECT EXISTS (SELECT 1 FROM a) AS found;

-- name: StudentNotifications :many
-- Student app → Notifications: own pushes of the last 30 days, newest first, paged by id (limit+1).
SELECT n.id, n.event, n.title, n.body, n.data, n.created_at
FROM notifications n
WHERE n.student_id = @student_id::bigint AND n.channel = 'push' AND n.created_at > now() - interval '30 days'
  AND (@after::bigint = 0 OR n.id < @after::bigint)
ORDER BY n.id DESC
LIMIT @lim::int;
