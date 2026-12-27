-- Live endpoints (docs/04: school live board, parent tracking, crew trip live). Positions come from the api's
-- in-memory map (internal/shared/live); these queries only scope the request and name the bus and trip. A running
-- trip is a `started` one dated yesterday or today (IST), so a trip running past midnight still counts.

-- name: LiveRows :many
-- Any live endpoint, the school's first request since the api's LISTEN (re)started: its vehicle_live rows, to warm
-- the in-memory map (RLS: this school's only).
SELECT vehicle_id, unit_id, trip_id, at, lat, lon, speed_kmh, heading, online
FROM vehicle_live;

-- name: LiveBoard :many
-- Portal → Live board (polled every 10 s): every bus in the user's scope that isn't retired, with its running trip
-- and route, and online = its installed unit is connected (M8R.12: from any unit message, fixes or not). At most 500
-- buses (a school has far fewer).
SELECT v.id, v.label, v.reg_no, v.campus_id, v.status,
       t.id AS trip_id, t.started_at, r.id AS route_id, r.code AS route_code, r.name AS route_name, r.direction,
       EXISTS (SELECT 1 FROM bus_units u WHERE u.tenant_id = v.tenant_id AND u.vehicle_id = v.id
                 AND u.status = 'installed' AND u.last_status->>'online' = 'true')::boolean AS online
FROM vehicles v
LEFT JOIN trips t ON t.tenant_id = v.tenant_id AND t.id = (
    SELECT tr.id FROM trips tr
    WHERE tr.tenant_id = v.tenant_id AND tr.vehicle_id = v.id AND tr.status = 'started'
      AND tr.service_date >= (now() AT TIME ZONE 'Asia/Kolkata')::date - 1
    ORDER BY tr.started_at DESC NULLS LAST, tr.id DESC
    LIMIT 1)
LEFT JOIN routes r ON r.tenant_id = t.tenant_id AND r.id = t.route_id
WHERE v.status <> 'retired'
  AND (sqlc.narg(scope)::bigint IS NULL OR v.campus_id = sqlc.narg(scope)::bigint)
ORDER BY v.label, v.id
LIMIT 500;

-- name: ParentLiveRoute :one
-- Parent app → Tracking (polled every 10 s): the route only if it carries one of this guardian's active children
-- (current links; invariant 3) — no row → 404 — with the route's running trip and its bus, if any (none → 409);
-- online as LiveBoard's.
SELECT r.id, t.id AS trip_id, t.started_at, t.vehicle_id, v.label AS vehicle_label, v.reg_no,
       EXISTS (SELECT 1 FROM bus_units u WHERE u.tenant_id = v.tenant_id AND u.vehicle_id = v.id
                 AND u.status = 'installed' AND u.last_status->>'online' = 'true')::boolean AS online
FROM routes r
LEFT JOIN trips t ON t.tenant_id = r.tenant_id AND t.id = (
    SELECT tr.id FROM trips tr
    WHERE tr.tenant_id = r.tenant_id AND tr.route_id = r.id AND tr.status = 'started'
      AND tr.service_date >= (now() AT TIME ZONE 'Asia/Kolkata')::date - 1
    ORDER BY tr.started_at DESC NULLS LAST, tr.id DESC
    LIMIT 1)
LEFT JOIN vehicles v ON v.tenant_id = t.tenant_id AND v.id = t.vehicle_id
WHERE r.id = @route_id::bigint
  AND EXISTS (SELECT 1
              FROM student_guardians sg
              JOIN students st ON st.tenant_id = sg.tenant_id AND st.id = sg.student_id
              WHERE sg.tenant_id = r.tenant_id AND sg.guardian_id = @guardian_id::bigint AND sg.is_active
                AND st.status = 'active' AND r.id IN (st.to_route_id, st.from_route_id));

-- name: StudentLiveRoute :one
-- Student app → Tracking: the route only if it is one of this student's own active routes — no row → 404;
-- with the route's running trip and its bus, if any (caller returns 404 when none running).
SELECT r.id, t.id AS trip_id, t.started_at, t.vehicle_id, v.label AS vehicle_label, v.reg_no,
       EXISTS (SELECT 1 FROM bus_units u WHERE u.tenant_id = v.tenant_id AND u.vehicle_id = v.id
                 AND u.status = 'installed' AND u.last_status->>'online' = 'true')::boolean AS online
FROM routes r
LEFT JOIN trips t ON t.tenant_id = r.tenant_id AND t.id = (
    SELECT tr.id FROM trips tr
    WHERE tr.tenant_id = r.tenant_id AND tr.route_id = r.id AND tr.status = 'started'
      AND tr.service_date >= (now() AT TIME ZONE 'Asia/Kolkata')::date - 1
    ORDER BY tr.started_at DESC NULLS LAST, tr.id DESC
    LIMIT 1)
LEFT JOIN vehicles v ON v.tenant_id = t.tenant_id AND v.id = t.vehicle_id
WHERE r.id = @route_id::bigint
  AND EXISTS (SELECT 1
              FROM students st
              WHERE st.tenant_id = r.tenant_id AND st.id = @student_id::bigint AND st.status = 'active'
                AND r.id IN (st.to_route_id, st.from_route_id));

-- name: CrewLiveTrip :one
-- Driver app → Trip live (polled every 10 s): the trip only if the caller is its driver or attendant — no row → 404;
-- online as LiveBoard's.
SELECT t.id, t.status, t.started_at, t.vehicle_id, v.label AS vehicle_label, v.reg_no,
       EXISTS (SELECT 1 FROM bus_units u WHERE u.tenant_id = v.tenant_id AND u.vehicle_id = v.id
                 AND u.status = 'installed' AND u.last_status->>'online' = 'true')::boolean AS online
FROM trips t
JOIN vehicles v ON v.tenant_id = t.tenant_id AND v.id = t.vehicle_id
WHERE t.id = @id::bigint
  AND EXISTS (SELECT 1 FROM crew c
              WHERE c.tenant_id = t.tenant_id AND c.user_id = @user_id::bigint
                AND c.id IN (t.driver_crew_id, t.attendant_crew_id));

-- name: TripEtaStops :many
-- Parent app → Tracking, driver app → Trip live (M4.2b, docs/05 §5): the running trip's active stops in route order
-- with their offset (learned, else planned) and what trip_stops recorded, for next_stop and ETAs; mine = one of
-- @guardian_id's active children gets on or off at this stop on this route (NULL guardian = crew: never mine). now =
-- the transaction's time, so the ETA and the request agree.
SELECT st.id, st.name, COALESCE(st.learned_offset_s, st.planned_offset_s)::integer AS offset_s,
       ts.arrived_at, ts.departed_at, COALESCE(ts.skipped, false)::boolean AS skipped,
       (sqlc.narg(guardian_id)::bigint IS NOT NULL AND EXISTS (
           SELECT 1
           FROM student_guardians sg
           JOIN students s ON s.tenant_id = sg.tenant_id AND s.id = sg.student_id
           WHERE sg.tenant_id = t.tenant_id AND sg.guardian_id = sqlc.narg(guardian_id)::bigint AND sg.is_active
             AND s.status = 'active'
             AND ((s.to_route_id = t.route_id AND s.to_stop_id = st.id)
                  OR (s.from_route_id = t.route_id AND s.from_stop_id = st.id))))::boolean AS mine,
       now()::timestamptz AS now
FROM trips t
JOIN stops st ON st.tenant_id = t.tenant_id AND st.route_id = t.route_id AND st.is_active
LEFT JOIN trip_stops ts ON ts.tenant_id = t.tenant_id AND ts.trip_id = t.id AND ts.stop_id = st.id
WHERE t.id = @trip_id::bigint
ORDER BY st.seq;

-- name: StudentTripEtaStops :many
-- Student app → Tracking: the running trip's active stops in route order, with mine = this student's own stop.
SELECT st.id, st.name, COALESCE(st.learned_offset_s, st.planned_offset_s)::integer AS offset_s,
       ts.arrived_at, ts.departed_at, COALESCE(ts.skipped, false)::boolean AS skipped,
       EXISTS (SELECT 1 FROM students s
               WHERE s.tenant_id = t.tenant_id AND s.id = @student_id::bigint AND s.status = 'active'
                 AND ((s.to_route_id = t.route_id AND s.to_stop_id = st.id)
                      OR (s.from_route_id = t.route_id AND s.from_stop_id = st.id)))::boolean AS mine,
       now()::timestamptz AS now
FROM trips t
JOIN stops st ON st.tenant_id = t.tenant_id AND st.route_id = t.route_id AND st.is_active
LEFT JOIN trip_stops ts ON ts.tenant_id = t.tenant_id AND ts.trip_id = t.id AND ts.stop_id = st.id
WHERE t.id = @trip_id::bigint
ORDER BY st.seq;
