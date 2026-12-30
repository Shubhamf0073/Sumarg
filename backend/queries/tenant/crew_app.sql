-- Driver app (M5.2, docs/04 "Driver / attendant app"): today's trips with stops and students, manual marks (QR
-- fallback) and incidents. RLS limits every query to the session's school; the crew member is matched on
-- crew.user_id = the session's user, as driver or attendant. "Today" is the IST date. Roster = active transport
-- students on the trip's route in its direction (to_route_id / from_route_id), absent ones too.

-- name: CrewToday :many
-- Today: my trips (driver or attendant) dated today or still running, by planned start.
SELECT t.id, t.status, t.service_date, to_char(r.planned_start, 'HH24:MI') AS planned_start,
       CASE WHEN c.id = t.driver_crew_id THEN 'driver' ELSE 'attendant' END::text AS role,
       r.id AS route_id, r.code AS route_code, r.name AS route_name, r.direction, v.label AS bus,
       t.inspection_ok, (t.inspection_override_at IS NOT NULL)::boolean AS overridden,
       t.started_at, t.ended_at, t.cancel_reason
FROM trips t
JOIN crew c     ON c.tenant_id = t.tenant_id AND c.user_id = @user_id::bigint
                   AND c.id IN (t.driver_crew_id, t.attendant_crew_id)
JOIN routes r   ON r.tenant_id = t.tenant_id AND r.id = t.route_id
JOIN vehicles v ON v.tenant_id = t.tenant_id AND v.id = t.vehicle_id
WHERE t.service_date = (now() AT TIME ZONE 'Asia/Kolkata')::date OR t.status = 'started'
ORDER BY t.service_date, r.planned_start, t.id;

-- name: CrewTodayStops :many
-- Today: the active stops of these trips' routes, in route order.
SELECT t.id AS trip_id, s.id, s.seq, s.name, s.lat, s.lon, s.planned_offset_s
FROM trips t
JOIN stops s ON s.tenant_id = t.tenant_id AND s.route_id = t.route_id AND s.is_active
WHERE t.id = ANY(@trip_ids::bigint[])
ORDER BY t.id, s.seq;

-- name: CrewTodayRoster :many
-- Today: each trip's roster with its stops (the one for the trip's direction counts; null = none, shown apart), a parent absence for that day and
-- direction, and the latest boarding on the trip that isn't voided. First names only (docs/07 §3).
SELECT t.id AS trip_id, s.id, split_part(s.name, ' ', 1)::text AS first_name, s.class_name, s.section,
       s.special_needs_note, (s.photo_file_id IS NOT NULL)::boolean AS has_photo,
       s.to_stop_id, s.from_stop_id,
       EXISTS (SELECT 1 FROM absences ab
               WHERE ab.tenant_id = s.tenant_id AND ab.student_id = s.id AND ab.on_date = t.service_date
                 AND ab.direction IN (r.direction, 'both') AND ab.cancelled_at IS NULL)::boolean AS absent,
       lb.kind AS last_kind, lb.at AS last_at, lb.method AS last_method, r.direction
FROM trips t
JOIN routes r   ON r.tenant_id = t.tenant_id AND r.id = t.route_id
JOIN students s ON s.tenant_id = t.tenant_id AND s.status = 'active' AND s.transport
                   AND (CASE r.direction WHEN 'to_school' THEN s.to_route_id ELSE s.from_route_id END) = r.id
LEFT JOIN boardings lb ON lb.tenant_id = t.tenant_id
                   AND lb.id = (SELECT b.id FROM boardings b
                                WHERE b.tenant_id = t.tenant_id AND b.trip_id = t.id AND b.student_id = s.id
                                  AND b.voided_at IS NULL
                                ORDER BY b.at DESC, b.id DESC LIMIT 1)
WHERE t.id = ANY(@trip_ids::bigint[])
ORDER BY t.id, s.name, s.id;

-- name: CrewMarkTrip :one
-- Manual mark: the trip, if I am its driver or attendant (no row → 404); status checked in Go.
SELECT t.id, t.status, t.route_id, t.vehicle_id
FROM trips t
WHERE t.id = @id::bigint
  AND EXISTS (SELECT 1 FROM crew c
              WHERE c.tenant_id = t.tenant_id AND c.user_id = @user_id::bigint
                AND c.id IN (t.driver_crew_id, t.attendant_crew_id));

-- name: SchoolCode :one
-- Manual mark by QR: the session's school code (the QR's first part must match).
SELECT code FROM tenants WHERE id = app_tenant();

-- name: CrewRosterStudent :one
-- Manual mark: the student on the trip's roster, by id or by admission number (QR); no row → not_on_roster.
SELECT s.id
FROM trips t
JOIN routes r   ON r.tenant_id = t.tenant_id AND r.id = t.route_id
JOIN students s ON s.tenant_id = t.tenant_id AND s.status = 'active' AND s.transport
                   AND (CASE r.direction WHEN 'to_school' THEN s.to_route_id ELSE s.from_route_id END) = r.id
WHERE t.id = @trip_id::bigint
  AND (sqlc.narg(student_id)::bigint IS NULL OR s.id = sqlc.narg(student_id)::bigint)
  AND (sqlc.narg(admission_no)::text IS NULL OR s.admission_no = sqlc.narg(admission_no)::text);

-- name: LockStudentBoardings :exec
-- Manual mark: serialises board/alight decisions for one student with ingest's taps — key space 1 = boardings, key =
-- student id mod 2^31−1 (Go: locks.StudentBoardings; ingest's LockStudentTaps takes the same).
SELECT pg_advisory_xact_lock(1, @lock_key::int);

-- name: ManualBoardingByKey :one
-- Manual mark: the boarding a retry of this Idempotency-Key already made (no row = new).
SELECT id, kind, at, method, stop_id FROM boardings WHERE source_key = @source_key::text;

-- name: CrewLastBoarding :one
-- Manual mark: the student's latest boarding on the trip that isn't voided (board/alight decision, docs/05 §3);
-- recent = less than min_ride_s before the transaction's now() (the new boarding's time) → a duplicate.
SELECT id, kind, at, method, stop_id, (at > now() - make_interval(secs => @min_ride_s::int))::boolean AS recent
FROM boardings
WHERE trip_id = @trip_id::bigint AND student_id = @student_id::bigint AND voided_at IS NULL AND at <= now()
ORDER BY at DESC, id DESC
LIMIT 1;

-- name: CrewNearestStop :one
-- Manual mark: the route's nearest active stop whose radius holds the phone (none = off-stop), as ingest's NearestStop.
SELECT id FROM (
    SELECT s.id, s.radius_m,
           2 * 6371000 * asin(sqrt(power(sin(radians(s.lat - @lat::double precision) / 2), 2)
               + cos(radians(@lat::double precision)) * cos(radians(s.lat))
                 * power(sin(radians(s.lon - @lon::double precision) / 2), 2))) AS dist_m
    FROM stops s
    WHERE s.route_id = @route_id::bigint AND s.is_active
) n
WHERE n.dist_m <= n.radius_m
ORDER BY n.dist_m
LIMIT 1;

-- name: InsertManualBoarding :one
-- Manual mark: the boarding now (method manual, by the caller), once per Idempotency-Key.
INSERT INTO boardings (tenant_id, trip_id, student_id, kind, method, at, stop_id, lat, lon, source_key, by_user_id)
VALUES (app_tenant(), @trip_id::bigint, @student_id::bigint, @kind::text, 'manual', now(), sqlc.narg(stop_id)::bigint,
        sqlc.narg(lat)::double precision, sqlc.narg(lon)::double precision, @source_key::text, @user_id::bigint)
ON CONFLICT (tenant_id, source_key) DO NOTHING
RETURNING id, kind, at, method, stop_id;

-- name: QueueManualBoardingNotices :execrows
-- Manual mark, same tx (human decision 2026-12-17: as a tap): one 'boarded'/'alighted' push per linked guardian of
-- the child, if the school has it on — ingest's QueueBoardingNotices under RLS. Only this child's first name.
INSERT INTO notifications (tenant_id, guardian_id, event, channel, title, body, data, dedupe_key)
SELECT b.tenant_id, sg.guardian_id,
       CASE b.kind WHEN 'board' THEN 'boarded' ELSE 'alighted' END, 'push',
       CASE b.kind WHEN 'board' THEN 'On the bus' ELSE 'Off the bus' END,
       split_part(s.name, ' ', 1)
         || CASE WHEN b.kind = 'board' THEN ' boarded ' || v.label
                 WHEN st.name IS NOT NULL THEN ' got off at ' || st.name
                 ELSE ' got off ' || v.label END
         || ' at ' || to_char(b.at AT TIME ZONE 'Asia/Kolkata', 'FMHH12:MI AM'),
       jsonb_build_object('screen', 'child', 'student_id', b.student_id, 'trip_id', b.trip_id,
                          'boarding_id', b.id, 'kind', b.kind, 'at', b.at, 'bus', v.label, 'stop', st.name,
                          'first_name', split_part(s.name, ' ', 1)),
       CASE b.kind WHEN 'board' THEN 'boarded:' ELSE 'alighted:' END || b.id || ':' || sg.guardian_id
FROM boardings b
JOIN trips t    ON t.tenant_id = b.tenant_id AND t.id = b.trip_id
JOIN vehicles v ON v.tenant_id = t.tenant_id AND v.id = t.vehicle_id
JOIN students s ON s.tenant_id = b.tenant_id AND s.id = b.student_id
LEFT JOIN tenant_settings ts ON ts.tenant_id = b.tenant_id
JOIN student_guardians sg ON sg.tenant_id = b.tenant_id AND sg.student_id = b.student_id AND sg.is_active
LEFT JOIN stops st ON st.tenant_id = b.tenant_id AND st.id = b.stop_id
WHERE b.id = @boarding_id::bigint
  AND coalesce(CASE b.kind WHEN 'board' THEN ts.notify_board ELSE ts.notify_alight END, true)
ON CONFLICT (tenant_id, dedupe_key) DO NOTHING;

-- name: QueueManualFromSchoolStarted :execrows
-- Manual mark, same tx: a board on a running from-school trip → one 'trip_started' push per linked guardian of the
-- child, once per trip — ingest's QueueFromSchoolStarted under RLS.
INSERT INTO notifications (tenant_id, guardian_id, event, channel, title, body, data, dedupe_key)
SELECT b.tenant_id, sg.guardian_id, 'trip_started', 'push', 'Bus started',
       v.label || ' (' || r.code || ') has started',
       jsonb_build_object('screen', 'tracking', 'trip_id', t.id, 'at', b.at, 'bus', v.label, 'route', r.code),
       'trip_started:' || t.id || ':' || sg.guardian_id
FROM boardings b
JOIN trips t    ON t.tenant_id = b.tenant_id AND t.id = b.trip_id AND t.status = 'started'
JOIN routes r   ON r.tenant_id = t.tenant_id AND r.id = t.route_id AND r.direction = 'from_school'
JOIN vehicles v ON v.tenant_id = t.tenant_id AND v.id = t.vehicle_id
LEFT JOIN tenant_settings ts ON ts.tenant_id = b.tenant_id
JOIN student_guardians sg ON sg.tenant_id = b.tenant_id AND sg.student_id = b.student_id AND sg.is_active
WHERE b.id = @boarding_id::bigint AND b.kind = 'board' AND b.voided_at IS NULL
  AND coalesce(ts.notify_trip_started, true)
ON CONFLICT (tenant_id, dedupe_key) DO NOTHING;

-- name: IncidentByKey :one
-- Incident: the one a retry of this Idempotency-Key already made (no row = new).
SELECT id, at, kind, status, trip_id, cardinality(photo_file_ids)::int AS photos
FROM incidents WHERE source_key = @source_key::text;

-- name: InsertIncidentPhoto :one
-- Incident: a photo's file row, once per (incident key, photo index); it expires like a boarding photo (the
-- school's photo_retention_days; human decision 2026-12-17 — invariant 6).
INSERT INTO files (tenant_id, kind, storage_key, content_type, bytes, sha256, expires_at, source_key)
SELECT app_tenant(), 'incident_photo', @storage_key::text, 'image/jpeg', @bytes::int, @sha256::bytea,
       now() + make_interval(days => coalesce(ts.photo_retention_days, 30)), @source_key::text
FROM (SELECT 1) one
LEFT JOIN tenant_settings ts ON ts.tenant_id = app_tenant()
ON CONFLICT (tenant_id, source_key) WHERE source_key IS NOT NULL DO UPDATE SET bytes = EXCLUDED.bytes
RETURNING id;

-- name: InsertIncident :one
-- Incident: the crew's report with the trip's bus, once per Idempotency-Key (a retry → no row).
INSERT INTO incidents (tenant_id, trip_id, vehicle_id, kind, description, photo_file_ids, reported_by, source_key)
VALUES (app_tenant(), sqlc.narg(trip_id)::bigint, sqlc.narg(vehicle_id)::bigint, @kind::text, @description::text,
        @photo_file_ids::bigint[], @user_id::bigint, @source_key::text)
ON CONFLICT (tenant_id, source_key) WHERE source_key IS NOT NULL DO NOTHING
RETURNING id;

-- ═══ M8R.14: not_on_bus clearance on manual mark (under RLS, sf_app) ═══

-- name: LockTenantNotOnBus :exec
-- Manual mark → M8R.14: serialises the school's not_on_bus clearance with ingest (taken strictly after key space 1).
-- Key space 4, key = tenant id mod 2^31−1 (Go: locks.TenantNotOnBus).
SELECT pg_advisory_xact_lock(4, @lock_key::int);

-- name: ClearOpenNotOnBusOnTrip :many
-- Manual mark → M8R.14: clears open trip_not_boarded rows for the student on trips of the same service_date and
-- direction as the manual mark's trip. Run under LockTenantNotOnBus.
UPDATE trip_not_boarded nb
SET cleared_at = @read_at::timestamptz,
    cleared_vehicle_id = @read_vehicle_id::bigint,
    cleared_trip_id = @read_trip_id::bigint
FROM trips t
JOIN routes r ON r.tenant_id = t.tenant_id AND r.id = t.route_id
JOIN trips rt ON rt.id = @read_trip_id::bigint
JOIN routes rr ON rr.tenant_id = rt.tenant_id AND rr.id = rt.route_id
WHERE nb.student_id = @student_id::bigint
  AND nb.cleared_at IS NULL
  AND t.tenant_id = nb.tenant_id AND t.id = nb.trip_id
  AND t.service_date = rt.service_date AND r.direction = rr.direction
RETURNING nb.trip_id, nb.student_id;

-- name: LockNotOnBusAlert :one
-- Manual mark → M8R.14: locks the trip's not_on_bus alert to update its details/student_id/resolution.
SELECT id, status, details FROM alerts
WHERE source_key = 'not_on_bus:' || @trip_id::bigint AND kind = 'not_on_bus'
FOR UPDATE;

-- name: UpdateNotOnBusAlert :exec
-- Manual mark → M8R.14: updates details and student_id, and resolves the alert when @resolve is true.
UPDATE alerts
SET details = @details::jsonb,
    student_id = sqlc.narg(student_id)::bigint,
    status = CASE WHEN @resolve::boolean AND status <> 'resolved' THEN 'resolved' ELSE status END,
    resolved_at = CASE WHEN @resolve::boolean AND status <> 'resolved' THEN GREATEST(at, @at::timestamptz) ELSE resolved_at END,
    resolution = CASE WHEN @resolve::boolean AND status <> 'resolved' THEN @resolution::text ELSE resolution END
WHERE id = @id::bigint AND kind = 'not_on_bus';
