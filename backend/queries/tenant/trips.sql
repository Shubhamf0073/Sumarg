-- School portal: Trips page — list/detail, cancel, add by hand (docs/04 "School portal", docs/05 §1). RLS limits
-- every query to the session's school; the scope parameter is the campus-scoped user's own campus (null = all
-- campuses), matched on the trip's route. "Today" is the IST date.

-- name: ListTrips :many
-- Trips list: one day's trips (default today), optionally one status, paged by id (limit+1).
SELECT t.id, t.service_date, t.status, t.route_id, r.code AS route_code, r.name AS route_name, r.direction,
       r.shift, r.planned_start, t.vehicle_id, v.label AS vehicle_label, v.reg_no, u.uid AS unit_uid,
       t.driver_crew_id, du.name AS driver_name, t.attendant_crew_id, au.name AS attendant_name,
       t.started_at, t.started_by, t.ended_at, t.ended_by, t.cancel_reason, t.inspection_ok,
       t.inspection_override_at, t.inspection_override_reason, t.distance_m, t.version, t.created_at
FROM trips t
JOIN routes r   ON r.tenant_id = t.tenant_id AND r.id = t.route_id
JOIN vehicles v ON v.tenant_id = t.tenant_id AND v.id = t.vehicle_id
LEFT JOIN bus_units u ON u.tenant_id = t.tenant_id AND u.id = t.unit_id
LEFT JOIN crew dc  ON dc.tenant_id = t.tenant_id AND dc.id = t.driver_crew_id
LEFT JOIN users du ON du.tenant_id = dc.tenant_id AND du.id = dc.user_id
LEFT JOIN crew ac  ON ac.tenant_id = t.tenant_id AND ac.id = t.attendant_crew_id
LEFT JOIN users au ON au.tenant_id = ac.tenant_id AND au.id = ac.user_id
WHERE t.service_date = COALESCE(sqlc.narg(service_date)::date, (now() AT TIME ZONE 'Asia/Kolkata')::date)
  AND (sqlc.narg(status)::text IS NULL OR t.status = sqlc.narg(status)::text)
  AND t.id > @after::bigint
  AND (sqlc.narg(scope)::bigint IS NULL OR r.campus_id = sqlc.narg(scope)::bigint)
ORDER BY t.id
LIMIT @lim::int;

-- name: GetTrip :one
-- Trip detail, and the trip shown after a cancel/add. No row = not this school's or out of scope (→ 404).
SELECT t.id, t.service_date, t.status, t.route_id, r.code AS route_code, r.name AS route_name, r.direction,
       r.shift, r.planned_start, t.vehicle_id, v.label AS vehicle_label, v.reg_no, u.uid AS unit_uid,
       t.driver_crew_id, du.name AS driver_name, t.attendant_crew_id, au.name AS attendant_name,
       t.started_at, t.started_by, t.ended_at, t.ended_by, t.cancel_reason, t.inspection_ok,
       t.inspection_override_at, t.inspection_override_reason, t.distance_m, t.version, t.created_at
FROM trips t
JOIN routes r   ON r.tenant_id = t.tenant_id AND r.id = t.route_id
JOIN vehicles v ON v.tenant_id = t.tenant_id AND v.id = t.vehicle_id
LEFT JOIN bus_units u ON u.tenant_id = t.tenant_id AND u.id = t.unit_id
LEFT JOIN crew dc  ON dc.tenant_id = t.tenant_id AND dc.id = t.driver_crew_id
LEFT JOIN users du ON du.tenant_id = dc.tenant_id AND du.id = dc.user_id
LEFT JOIN crew ac  ON ac.tenant_id = t.tenant_id AND ac.id = t.attendant_crew_id
LEFT JOIN users au ON au.tenant_id = ac.tenant_id AND au.id = ac.user_id
WHERE t.id = @id::bigint
  AND (sqlc.narg(scope)::bigint IS NULL OR r.campus_id = sqlc.narg(scope)::bigint);

-- name: TripRouteCampus :one
-- Add trip, step 1: the route's campus, to lock it before the route (campus → route, the order a campus edit
-- takes). No row = not this school's route or out of scope (→ 404).
SELECT campus_id FROM routes
WHERE id = @id::bigint
  AND (sqlc.narg(scope)::bigint IS NULL OR campus_id = sqlc.narg(scope)::bigint);

-- name: LockTripRoute :one
-- Add trip, step 2 (after LockCampusActive): the route FOR SHARE, so a racing route edit serialises with the trip
-- taking its vehicle and crew; and whether the date is today … +30 days (IST).
SELECT campus_id, is_active, vehicle_id,
       (@service_date::date BETWEEN (now() AT TIME ZONE 'Asia/Kolkata')::date
                                AND (now() AT TIME ZONE 'Asia/Kolkata')::date + 30)::boolean AS in_range
FROM routes
WHERE id = @id::bigint
FOR SHARE;

-- name: AddTrip :one
-- Add trip, step 3: a scheduled trip with the route's vehicle, crew and installed unit. The route's trip that day
-- already there: a cancelled one is brought back with the current vehicle/crew/unit (restored = true); any other
-- → no row (409 trip_exists).
INSERT INTO trips (tenant_id, route_id, service_date, vehicle_id, unit_id, driver_crew_id, attendant_crew_id)
SELECT r.tenant_id, r.id, @service_date::date, r.vehicle_id, u.id, r.driver_crew_id, r.attendant_crew_id
FROM routes r
LEFT JOIN bus_units u ON u.tenant_id = r.tenant_id AND u.vehicle_id = r.vehicle_id AND u.status = 'installed'
WHERE r.id = @route_id::bigint AND r.vehicle_id IS NOT NULL
ON CONFLICT (tenant_id, route_id, service_date) DO UPDATE
SET status = 'scheduled', vehicle_id = EXCLUDED.vehicle_id, unit_id = EXCLUDED.unit_id,
    driver_crew_id = EXCLUDED.driver_crew_id, attendant_crew_id = EXCLUDED.attendant_crew_id,
    cancel_reason = NULL, version = trips.version + 1
WHERE trips.status = 'cancelled'
RETURNING id, (xmax <> 0)::boolean AS restored;

-- name: CancelTrip :one
-- Cancel trip, conditional on the version the page was loaded with and on the trip not having started. Scope is
-- checked by GetTrip first; no row → a re-read tells which (409 trip_not_scheduled / trip_changed).
UPDATE trips SET status = 'cancelled', cancel_reason = @reason::text, version = version + 1
WHERE id = @id::bigint AND version = @version::int AND status = 'scheduled'
RETURNING id;

-- name: QueueTripCancelled :execrows
-- Cancel trip / holiday for today, same tx as the cancel: one 'trip_cancelled' push per guardian of the trip's
-- riders (active transport students on the route in its direction; linked guardians only), once per trip
-- (dedupe). English text here; the sender (M4.4) renders the guardian's language from data and decides push, SMS
-- fallback or skip. No other child's name goes in it.
INSERT INTO notifications (tenant_id, guardian_id, event, channel, title, body, data, dedupe_key)
SELECT DISTINCT t.tenant_id, sg.guardian_id, 'trip_cancelled', 'push', 'Bus not running',
       v.label || ' (' || r.code || ') won''t run '
         || CASE WHEN t.service_date = (now() AT TIME ZONE 'Asia/Kolkata')::date THEN 'today'
                 ELSE 'on ' || to_char(t.service_date, 'FMDD Mon') END
         || ': ' || CASE WHEN t.cancel_reason = 'holiday' THEN 'school holiday' ELSE coalesce(t.cancel_reason, 'cancelled') END,
       jsonb_build_object('screen', 'home', 'trip_id', t.id, 'service_date', t.service_date,
                          'bus', v.label, 'route', r.code, 'holiday', t.cancel_reason = 'holiday',
                          'reason', t.cancel_reason),
       'trip_cancelled:' || t.id || ':' || sg.guardian_id
FROM trips t
JOIN routes r   ON r.tenant_id = t.tenant_id AND r.id = t.route_id
JOIN vehicles v ON v.tenant_id = t.tenant_id AND v.id = t.vehicle_id
JOIN students s ON s.tenant_id = t.tenant_id AND s.status = 'active' AND s.transport
               AND CASE r.direction WHEN 'to_school' THEN s.to_route_id ELSE s.from_route_id END = r.id
JOIN student_guardians sg ON sg.tenant_id = s.tenant_id AND sg.student_id = s.id AND sg.is_active
WHERE t.id = ANY (@trip_ids::bigint[]) AND t.status = 'cancelled'
ON CONFLICT (tenant_id, dedupe_key) DO NOTHING;

-- name: LockSchoolTrip :one
-- Admin start / end (transport, M8R.16): the trip, locked (before the bus's lock, as the driver's start), if it is in
-- the caller's scope (no row → 404); whether it is today's (IST) and its inspection gate.
SELECT t.id, t.status, t.vehicle_id, t.version, t.inspection_ok,
       (t.inspection_override_at IS NOT NULL)::boolean AS overridden,
       (t.service_date = (now() AT TIME ZONE 'Asia/Kolkata')::date)::boolean AS is_today
FROM trips t
JOIN routes r ON r.tenant_id = t.tenant_id AND r.id = t.route_id
WHERE t.id = @id::bigint
  AND (sqlc.narg(scope)::bigint IS NULL OR r.campus_id = sqlc.narg(scope)::bigint)
FOR UPDATE OF t;

-- name: StartTripByAdmin :one
-- Admin start: the scheduled trip runs from now (started_by admin), conditional on the version the page loaded.
UPDATE trips SET status = 'started', started_at = now(), started_by = 'admin', version = version + 1
WHERE id = @id::bigint AND status = 'scheduled' AND version = @version::int
RETURNING id;

-- name: EndTripByAdmin :one
-- Admin end: the running trip is completed now (ended_by admin), conditional on the version the page loaded.
UPDATE trips SET status = 'completed', ended_at = now(), ended_by = 'admin', version = version + 1
WHERE id = @id::bigint AND status = 'started' AND version = @version::int
RETURNING id;

-- name: TripScanLists :many
-- Trip detail → cabin scans (M8R.13, docs/05 §3): a to-school trip's "arrived with" list and a from-school trip's
-- departure scans, oldest first. The caller has loaded the trip in scope first (GetTrip).
SELECT kind, at, student_ids, unknown_cards, known FROM trip_scan_lists
WHERE trip_id = @trip_id::bigint
ORDER BY at, id;

-- name: TripScanStudents :many
-- Trip detail → cabin scans: the names of the students the scans found, and every active transport student of the
-- trip's route (on_route) so the portal can show who wasn't read.
SELECT s.id, s.name, (s.status = 'active' AND s.transport
                      AND (s.to_route_id = @route_id::bigint OR s.from_route_id = @route_id::bigint))::boolean AS on_route
FROM students s
WHERE s.id = ANY(@ids::bigint[])
   OR (s.status = 'active' AND s.transport AND (s.to_route_id = @route_id::bigint OR s.from_route_id = @route_id::bigint))
ORDER BY s.name, s.id;

-- name: TripNotBoarded :many
-- Trip detail → not boarded (M8R.14, docs/05 §3): students judged not on any bus for this trip, and whether a
-- later read on another bus cleared them. The caller has loaded the trip in scope first (GetTrip); for a
-- campus-scoped user, clearing bus/trip details from another campus are masked to null (cleared_at stays visible).
SELECT nb.student_id, s.name AS student_name, nb.at, nb.cleared_at,
       v.id AS cleared_vehicle_id, v.label AS cleared_bus_label, ct.id AS cleared_trip_id
FROM trip_not_boarded nb
JOIN students s ON s.tenant_id = nb.tenant_id AND s.id = nb.student_id
LEFT JOIN vehicles v ON v.tenant_id = nb.tenant_id AND v.id = nb.cleared_vehicle_id
                    AND (sqlc.narg(scope)::bigint IS NULL OR v.campus_id = sqlc.narg(scope)::bigint)
LEFT JOIN trips ct   ON ct.tenant_id = nb.tenant_id AND ct.id = nb.cleared_trip_id
                    AND EXISTS (SELECT 1 FROM routes cr
                                WHERE cr.tenant_id = ct.tenant_id AND cr.id = ct.route_id
                                  AND (sqlc.narg(scope)::bigint IS NULL OR cr.campus_id = sqlc.narg(scope)::bigint))
WHERE nb.trip_id = @trip_id::bigint
ORDER BY (nb.cleared_at IS NOT NULL), s.name, nb.student_id;
