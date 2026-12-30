-- Trip start/end outside the portal (M4.2, docs/05 §1): the unit's TRIP_START/TRIP_END events (ingest), the
-- TRIP_START/TRIP_END commands for trips the app started or ended (ingest), the re-check of no_trip taps once their
-- trip has started (ingest) and the nightly end of trips left running (worker). Platform pool (BYPASSRLS): tenant
-- and bus come from bus_units (invariant 1) and every query names the tenant, except the cross-school scans of the
-- ingest/worker loops, which carry each row's own tenant_id into every join.

-- name: LockBusTripsPlatform :exec
-- Unit TRIP_START: the same per-bus lock as the driver app's start (key space 2, Go: locks.BusTrips).
SELECT pg_advisory_xact_lock(2, @lock_key::int);

-- name: UnitTrip :one
-- Unit TRIP_START/TRIP_END: the trip the unit names, only if it is this bus's and dated the event's IST day or the
-- one before (a stale or other bus's id → no row → ignored). Locked.
SELECT id, status, started_at FROM trips
WHERE tenant_id = @tenant_id::bigint AND id = @id::bigint AND vehicle_id = @vehicle_id::bigint
  AND service_date BETWEEN @day_before::date AND @day::date
FOR UPDATE;

-- name: RunningTripOnBusPlatform :one
-- Unit TRIP_START: the bus's other running trip (ended first: the unit has moved on to a new trip).
SELECT id, started_at FROM trips
WHERE tenant_id = @tenant_id::bigint AND vehicle_id = @vehicle_id::bigint AND status = 'started' AND id <> @id::bigint
FOR UPDATE;

-- name: EndTripAt :one
-- Unit TRIP_END (by unit) / a new unit TRIP_START or M8R.29 auto-end (by auto): the running trip ends at the
-- event's time, never before it started.
UPDATE trips SET status = 'completed', ended_at = @at::timestamptz, ended_by = @ended_by::text, version = version + 1
WHERE tenant_id = @tenant_id::bigint AND id = @id::bigint AND status = 'started' AND started_at <= @at::timestamptz
RETURNING id;

-- name: RunningTripsToAutoEnd :many
-- M8R.29 automatic trip end (TripFollowUp): keyset-paginated running trips since @day_before that have an unbroken
-- known 0-card stop/empty cabin scan paired with a fresh, unbroken in-geofence fix from a currently assigned, active
-- crew member. Exact per-crew cross-crew, ignition, recheck, manual-rider, and departure guards run in Go.
SELECT t.tenant_id, t.id, t.vehicle_id
FROM trips t
JOIN routes r ON r.tenant_id = t.tenant_id AND r.id = t.route_id
JOIN campuses c ON c.tenant_id = r.tenant_id AND c.id = r.campus_id
WHERE t.status = 'started' AND t.service_date >= @day_before::date
  AND (t.tenant_id > @after_tenant_id::bigint
       OR (t.tenant_id = @after_tenant_id::bigint AND t.id > @after_id::bigint))
  AND EXISTS (
      SELECT 1 FROM unit_events e
      WHERE e.tenant_id = t.tenant_id AND e.vehicle_id = t.vehicle_id
        AND e.at >= t.started_at
        AND e.kind = 'SCAN' AND e.result = 'scan'
        AND e.d->>'why' IN ('stop', 'empty')
        AND e.scan_cards = '{}'::text[]
        AND (e.trip_id = t.id OR (e.trip_id IS NULL AND e.d->>'why' = 'empty'))
        AND NOT EXISTS (
            SELECT 1 FROM unit_events e2
            WHERE e2.tenant_id = t.tenant_id AND e2.vehicle_id = t.vehicle_id
              AND e2.kind = 'SCAN'
              AND (e2.at > e.at OR (e2.at = e.at AND e2.id > e.id))
              AND (e2.scan_cards IS NULL OR cardinality(e2.scan_cards) > 0)
        )
        AND EXISTS (
            SELECT 1 FROM trip_crew_positions tcp
            JOIN crew cr ON cr.tenant_id = tcp.tenant_id AND cr.id = tcp.crew_id
                         AND cr.id IN (t.driver_crew_id, t.attendant_crew_id)
            JOIN users u ON u.tenant_id = cr.tenant_id AND u.id = cr.user_id AND u.is_active
            WHERE tcp.tenant_id = t.tenant_id AND tcp.trip_id = t.id
              AND tcp.at >= t.started_at
              AND e.at <= tcp.at + interval '10 minutes'
              AND 2 * 6371000 * asin(sqrt(power(sin(radians(c.lat - tcp.lat) / 2), 2)
                    + cos(radians(tcp.lat)) * cos(radians(c.lat)) * power(sin(radians(c.lon - tcp.lon) / 2), 2))) <= c.geofence_m
              AND NOT EXISTS (
                  SELECT 1 FROM trip_crew_positions tcp2
                  WHERE tcp2.tenant_id = tcp.tenant_id AND tcp2.trip_id = tcp.trip_id
                    AND tcp2.crew_id = tcp.crew_id AND tcp2.at > tcp.at
                    AND 2 * 6371000 * asin(sqrt(power(sin(radians(c.lat - tcp2.lat) / 2), 2)
                          + cos(radians(tcp2.lat)) * cos(radians(c.lat)) * power(sin(radians(c.lon - tcp2.lon) / 2), 2))) > c.geofence_m
              )
        )
  )
ORDER BY t.tenant_id, t.id
LIMIT 200;

-- name: LockRunningTripForAutoEnd :one
-- M8R.29 automatic trip end (TripFollowUp): locks a running trip AFTER locks.BusTrips (key space 2).
SELECT t.id, t.tenant_id, t.route_id, t.vehicle_id, t.started_at, r.direction,
       c.lat AS campus_lat, c.lon AS campus_lon, c.geofence_m AS campus_geofence_m,
       GREATEST(
           LEAST(t.started_at, ((t.service_date + r.planned_start) AT TIME ZONE 'Asia/Kolkata') - interval '30 minutes'),
           coalesce((SELECT max(p.ended_at) FROM trips p
                     WHERE p.tenant_id = t.tenant_id AND p.vehicle_id = t.vehicle_id AND p.id <> t.id
                       AND p.started_at < t.started_at AND p.ended_at IS NOT NULL),
                    '-infinity'::timestamptz)
       )::timestamptz AS window_start,
       coalesce((SELECT u.id FROM bus_units u
                 WHERE u.tenant_id = t.tenant_id AND u.vehicle_id = t.vehicle_id AND u.status = 'installed'
                 LIMIT 1), 0)::bigint AS installed_unit_id
FROM trips t
JOIN routes r ON r.tenant_id = t.tenant_id AND r.id = t.route_id
JOIN campuses c ON c.tenant_id = r.tenant_id AND c.id = r.campus_id
WHERE t.tenant_id = @tenant_id::bigint AND t.id = @id::bigint AND t.vehicle_id = @vehicle_id::bigint
  AND t.status = 'started'
FOR UPDATE OF t SKIP LOCKED;

-- name: LockRunningTripOnBusForAutoEnd :one
-- M8R.29 automatic trip end (StoreEvents post-commit pass): locks the bus's running trip AFTER locks.BusTrips.
SELECT t.id, t.tenant_id, t.route_id, t.vehicle_id, t.started_at, r.direction,
       c.lat AS campus_lat, c.lon AS campus_lon, c.geofence_m AS campus_geofence_m,
       GREATEST(
           LEAST(t.started_at, ((t.service_date + r.planned_start) AT TIME ZONE 'Asia/Kolkata') - interval '30 minutes'),
           coalesce((SELECT max(p.ended_at) FROM trips p
                     WHERE p.tenant_id = t.tenant_id AND p.vehicle_id = t.vehicle_id AND p.id <> t.id
                       AND p.started_at < t.started_at AND p.ended_at IS NOT NULL),
                    '-infinity'::timestamptz)
       )::timestamptz AS window_start,
       coalesce((SELECT u.id FROM bus_units u
                 WHERE u.tenant_id = t.tenant_id AND u.vehicle_id = t.vehicle_id AND u.status = 'installed'
                 LIMIT 1), 0)::bigint AS installed_unit_id
FROM trips t
JOIN routes r ON r.tenant_id = t.tenant_id AND r.id = t.route_id
JOIN campuses c ON c.tenant_id = r.tenant_id AND c.id = r.campus_id
WHERE t.tenant_id = @tenant_id::bigint AND t.vehicle_id = @vehicle_id::bigint AND t.status = 'started'
FOR UPDATE OF t SKIP LOCKED;

-- name: TripCrewPositionsForAutoEnd :many
-- M8R.29 automatic trip end: crew phone fixes on the running trip since started_at from currently assigned, active
-- crew members only (so deactivated or unassigned crew fixes never trigger or poison auto-end), oldest first.
SELECT tcp.id, tcp.crew_id, tcp.at, tcp.lat, tcp.lon
FROM trip_crew_positions tcp
JOIN trips t ON t.tenant_id = tcp.tenant_id AND t.id = tcp.trip_id
JOIN crew cr ON cr.tenant_id = tcp.tenant_id AND cr.id = tcp.crew_id
             AND cr.id IN (t.driver_crew_id, t.attendant_crew_id)
JOIN users u ON u.tenant_id = cr.tenant_id AND u.id = cr.user_id AND u.is_active
WHERE tcp.tenant_id = @tenant_id::bigint AND tcp.trip_id = @trip_id::bigint
  AND tcp.at >= @started_at::timestamptz
ORDER BY tcp.at ASC, tcp.id ASC;

-- name: BusEventsForAutoEnd :many
-- M8R.29 automatic trip end: SCAN/DOOR/TAP/IGN_OFF/IGN_ON events on the bus since @since
-- (min(window_start, started_at - 30m) to include unsettled pre-start pending doors, no_trip recheck reads,
-- and pre-start ignition state), oldest first.
SELECT id, at, kind, coalesce(result, '')::text AS result, coalesce(d->>'why', '')::text AS why, scan_cards, trip_id
FROM unit_events
WHERE tenant_id = @tenant_id::bigint AND vehicle_id = @vehicle_id::bigint
  AND at >= @since::timestamptz
  AND kind IN ('SCAN', 'DOOR', 'TAP', 'IGN_OFF', 'IGN_ON')
ORDER BY at ASC, id ASC;

-- name: TripBoardingSummaryForAutoEnd :one
-- M8R.29 automatic trip end: non-voided boarding summary for the trip (including cardless manual onboard riders).
SELECT (count(*) > 0)::boolean AS has_any_boarding,
       (count(*) FILTER (WHERE b.kind = 'board') > 0)::boolean AS has_board,
       coalesce(max(b.at) FILTER (WHERE b.kind = 'board'), 'epoch'::timestamptz)::timestamptz AS latest_board_at,
       EXISTS (
           SELECT 1 FROM (
               SELECT DISTINCT ON (b2.student_id) b2.kind
               FROM boardings b2
               WHERE b2.tenant_id = @tenant_id::bigint AND b2.trip_id = @trip_id::bigint AND b2.voided_at IS NULL
               ORDER BY b2.student_id, b2.at DESC, b2.id DESC
           ) last_b
           WHERE last_b.kind = 'board'
       )::boolean AS has_onboard_rider,
       EXISTS (
           SELECT 1 FROM (
               SELECT DISTINCT ON (b2.student_id) b2.kind, b2.method
               FROM boardings b2
               WHERE b2.tenant_id = @tenant_id::bigint AND b2.trip_id = @trip_id::bigint AND b2.voided_at IS NULL
               ORDER BY b2.student_id, b2.at DESC, b2.id DESC
           ) last_b
           WHERE last_b.kind = 'board' AND last_b.method = 'manual'
       )::boolean AS has_manual_onboard_rider
FROM boardings b
WHERE b.tenant_id = @tenant_id::bigint AND b.trip_id = @trip_id::bigint AND b.voided_at IS NULL;

-- name: LinkEmptyScanTrip :exec
-- M8R.29 automatic trip end: links the unattached empty-bus scan that ended the trip (scoped to tenant + vehicle).
UPDATE unit_events SET trip_id = @trip_id::bigint
WHERE tenant_id = @tenant_id::bigint AND vehicle_id = @vehicle_id::bigint AND id = @event_id::bigint
  AND trip_id IS NULL AND kind = 'SCAN' AND d->>'why' = 'empty';

-- name: StartTripByUnit :one
-- Unit TRIP_START: the scheduled trip runs from the event's time (started_by unit). No inspection gate: the bus is
-- already moving with children on it (docs/05 §1).
UPDATE trips SET status = 'started', started_at = @at::timestamptz, started_by = 'unit', version = version + 1
WHERE tenant_id = @tenant_id::bigint AND id = @id::bigint AND status = 'scheduled'
RETURNING id;

-- name: ExistingUnitEventSourceKeys :many
-- M8R.26 pre-insert guard: source_keys already stored in unit_events for this tenant, so prepareAutoStartsForBatch
-- skips resent/duplicate events identically to InsertUnitEvent (invariant 5).
SELECT source_key FROM unit_events
WHERE tenant_id = @tenant_id::bigint AND source_key = ANY(@source_keys::text[]);

-- name: StartTripByAuto :one
-- M8R.26 automatic trip start: the scheduled trip runs from @at (started_by auto), refreshing unit_id to the bus's
-- currently installed unit so a mid-day swap stays linked to the trip. No inspection gate (V37).
UPDATE trips SET status = 'started', started_at = @at::timestamptz, started_by = 'auto',
                 unit_id = coalesce((SELECT bu.id FROM bus_units bu
                                     WHERE bu.tenant_id = trips.tenant_id AND bu.vehicle_id = trips.vehicle_id
                                       AND bu.status = 'installed' LIMIT 1), unit_id),
                 version = version + 1
WHERE tenant_id = @tenant_id::bigint AND id = @id::bigint AND status = 'scheduled'
RETURNING id;

-- name: UpcomingScheduledTripWindow :one
-- M8R.26 pre-window check: locks an upcoming scheduled trip whose pre-start window [planned_start - 30m,
-- planned_start) holds @at, so an older still-running trip on a phone-less bus is auto-ended before the new reads.
SELECT t.id,
       (((t.service_date + r.planned_start) AT TIME ZONE 'Asia/Kolkata') - interval '30 minutes')::timestamptz AS window_start
FROM trips t
JOIN routes r ON r.tenant_id = t.tenant_id AND r.id = t.route_id
WHERE t.tenant_id = @tenant_id::bigint AND t.vehicle_id = @vehicle_id::bigint
  AND t.service_date = @day::date AND t.status = 'scheduled'
  AND @at::timestamptz >= ((t.service_date + r.planned_start) AT TIME ZONE 'Asia/Kolkata') - interval '30 minutes'
  AND @at::timestamptz < ((t.service_date + r.planned_start) AT TIME ZONE 'Asia/Kolkata')
ORDER BY r.planned_start ASC, t.id ASC
LIMIT 1
FOR UPDATE OF t SKIP LOCKED;

-- name: ScheduledTripDueForAutoStart :one
-- M8R.26 inline auto-start on a qualifying active-school card read at @at on (@tenant_id, @vehicle_id):
-- locks the scheduled trip due now (planned_start <= @at <= planned_start + 2h, no newer non-cancelled trip window
-- already active at @at). SKIP LOCKED avoids stalling live ingest against a concurrent start.
SELECT t.id, ((t.service_date + r.planned_start) AT TIME ZONE 'Asia/Kolkata')::timestamptz AS planned_start_at
FROM trips t
JOIN routes r ON r.tenant_id = t.tenant_id AND r.id = t.route_id
WHERE t.tenant_id = @tenant_id::bigint AND t.vehicle_id = @vehicle_id::bigint
  AND t.service_date = @day::date AND t.status = 'scheduled'
  AND @at::timestamptz >= ((t.service_date + r.planned_start) AT TIME ZONE 'Asia/Kolkata')
  AND @at::timestamptz <= ((t.service_date + r.planned_start) AT TIME ZONE 'Asia/Kolkata') + interval '2 hours'
  AND NOT EXISTS (
      SELECT 1 FROM trips nt
      JOIN routes nr ON nr.tenant_id = nt.tenant_id AND nr.id = nt.route_id
      WHERE nt.tenant_id = t.tenant_id AND nt.vehicle_id = t.vehicle_id
        AND nt.service_date = t.service_date AND nt.id <> t.id AND nt.status <> 'cancelled'
        AND nr.planned_start > r.planned_start
        AND @at::timestamptz >= ((nt.service_date + nr.planned_start) AT TIME ZONE 'Asia/Kolkata') - interval '30 minutes'
  )
ORDER BY r.planned_start DESC, t.id DESC
LIMIT 1
FOR UPDATE OF t SKIP LOCKED;

-- name: ScheduledTripsToAutoStart :many
-- M8R.26 periodic auto-start (TripFollowUp every 10 s): scheduled trips of @day whose planned_start has arrived
-- (up to +2 h, no newer non-cancelled trip window already active at @now) with a pre-start Rev R active-school card
-- read (DOOR or non-empty SCAN; v1 TAP units keep TRIP_START) in [planned_start - 30m, @now]. Uses unit_events_no_trip_reads.
SELECT t.tenant_id, t.id, t.vehicle_id,
       GREATEST(((t.service_date + r.planned_start) AT TIME ZONE 'Asia/Kolkata'), rd.first_at)::timestamptz AS start_at
FROM trips t
JOIN routes r ON r.tenant_id = t.tenant_id AND r.id = t.route_id
JOIN LATERAL (
    SELECT min(e.at)::timestamptz AS first_at
    FROM unit_events e
    WHERE e.tenant_id = t.tenant_id AND e.vehicle_id = t.vehicle_id
      AND e.trip_id IS NULL AND e.kind IN ('DOOR', 'SCAN')
      AND e.at >= ((t.service_date + r.planned_start) AT TIME ZONE 'Asia/Kolkata') - interval '30 minutes'
      AND e.at <= @now::timestamptz
      AND EXISTS (
          SELECT 1 FROM rfid_cards rc
          WHERE rc.tenant_id = e.tenant_id
            AND rc.issued_at <= e.at AND (rc.revoked_at IS NULL OR rc.revoked_at > e.at)
            AND (
                (e.kind = 'DOOR' AND e.result = 'no_trip' AND rc.uid = e.d->>'uid')
                OR (e.kind = 'SCAN' AND coalesce(e.d->>'why', '') <> 'empty'
                    AND rc.uid = ANY(coalesce(e.scan_cards,
                        CASE WHEN jsonb_typeof(e.d->'in') = 'array'
                             THEN ARRAY(SELECT jsonb_array_elements_text(e.d->'in'))
                             ELSE '{}'::text[] END)))
            )
      )
      AND NOT EXISTS (
          SELECT 1 FROM trips p
          WHERE p.tenant_id = t.tenant_id AND p.vehicle_id = t.vehicle_id AND p.id <> t.id
            AND p.status IN ('started', 'completed')
            AND p.started_at < ((t.service_date + r.planned_start) AT TIME ZONE 'Asia/Kolkata')
            AND coalesce(p.ended_at, 'infinity'::timestamptz) > e.at
      )
) rd ON rd.first_at IS NOT NULL
WHERE t.status = 'scheduled' AND t.service_date = @day::date
  AND @now::timestamptz >= ((t.service_date + r.planned_start) AT TIME ZONE 'Asia/Kolkata')
  AND @now::timestamptz <= ((t.service_date + r.planned_start) AT TIME ZONE 'Asia/Kolkata') + interval '2 hours'
  AND NOT EXISTS (
      SELECT 1 FROM trips nt
      JOIN routes nr ON nr.tenant_id = nt.tenant_id AND nr.id = nt.route_id
      WHERE nt.tenant_id = t.tenant_id AND nt.vehicle_id = t.vehicle_id
        AND nt.service_date = t.service_date AND nt.id <> t.id AND nt.status <> 'cancelled'
        AND nr.planned_start > r.planned_start
        AND @now::timestamptz >= ((nt.service_date + nr.planned_start) AT TIME ZONE 'Asia/Kolkata') - interval '30 minutes'
  )
ORDER BY t.tenant_id, t.id
LIMIT 200;

-- name: LockScheduledTripForAutoStart :one
-- M8R.26 periodic auto-start: locks the scheduled trip before taking LockBusTripsPlatform (matching driver/unit
-- order) and re-verifies vehicle_id, service_date, the [planned_start, planned_start + 2h] due window, and newer-trip
-- disambiguation under FOR UPDATE OF t so a concurrent cancel/route-swap/restore or planned_start edit skips cleanly.
SELECT t.id, t.status
FROM trips t
JOIN routes r ON r.tenant_id = t.tenant_id AND r.id = t.route_id
WHERE t.tenant_id = @tenant_id::bigint AND t.id = @id::bigint AND t.vehicle_id = @vehicle_id::bigint
  AND t.service_date = @day::date AND t.status = 'scheduled'
  AND @now::timestamptz >= ((t.service_date + r.planned_start) AT TIME ZONE 'Asia/Kolkata')
  AND @now::timestamptz <= ((t.service_date + r.planned_start) AT TIME ZONE 'Asia/Kolkata') + interval '2 hours'
  AND NOT EXISTS (
      SELECT 1 FROM trips nt
      JOIN routes nr ON nr.tenant_id = nt.tenant_id AND nr.id = nt.route_id
      WHERE nt.tenant_id = t.tenant_id AND nt.vehicle_id = t.vehicle_id
        AND nt.service_date = t.service_date AND nt.id <> t.id AND nt.status <> 'cancelled'
        AND nr.planned_start > r.planned_start
        AND @now::timestamptz >= ((nt.service_date + nr.planned_start) AT TIME ZONE 'Asia/Kolkata') - interval '30 minutes'
  )
FOR UPDATE OF t;

-- name: NotifyTripsPlatform :exec
-- A trip started or ended in this tx: wakes ingest's trip follow-up (commands, no_trip re-check) on commit.
SELECT pg_notify('sf_trips', '');

-- name: QueueTripStartedPlatform :execrows
-- Unit TRIP_START, same tx (M4.4b, docs/05 §6): as the app's QueueTripStarted — a to-school trip that just started →
-- one 'trip_started' push per linked guardian of the route's riders not marked absent for it that day, once per trip.
INSERT INTO notifications (tenant_id, guardian_id, event, channel, title, body, data, dedupe_key)
SELECT DISTINCT t.tenant_id, sg.guardian_id, 'trip_started', 'push', 'Bus started',
       v.label || ' (' || r.code || ') has started',
       jsonb_build_object('screen', 'tracking', 'trip_id', t.id, 'at', t.started_at, 'bus', v.label,
                          'route', r.code),
       'trip_started:' || t.id || ':' || sg.guardian_id
FROM trips t
JOIN routes r   ON r.tenant_id = t.tenant_id AND r.id = t.route_id AND r.direction = 'to_school'
JOIN vehicles v ON v.tenant_id = t.tenant_id AND v.id = t.vehicle_id
LEFT JOIN tenant_settings ts ON ts.tenant_id = t.tenant_id
JOIN students s ON s.tenant_id = t.tenant_id AND s.status = 'active' AND s.transport AND s.to_route_id = r.id
JOIN student_guardians sg ON sg.tenant_id = s.tenant_id AND sg.student_id = s.id AND sg.is_active
WHERE t.tenant_id = @tenant_id::bigint AND t.id = @trip_id::bigint AND t.status = 'started'
  AND coalesce(ts.notify_trip_started, true)
  AND NOT EXISTS (SELECT 1 FROM absences ab
                  WHERE ab.tenant_id = s.tenant_id AND ab.student_id = s.id AND ab.on_date = t.service_date
                    AND ab.direction IN ('to_school', 'both') AND ab.cancelled_at IS NULL)
ON CONFLICT (tenant_id, dedupe_key) DO NOTHING;

-- name: QueueArrivedSchoolPlatform :execrows
-- Unit TRIP_END (or a unit TRIP_START ending the bus's running trip), same tx (M4.4b, docs/05 §6): as the app's
-- QueueArrivedSchool, but the bus is where the unit's event puts it (@lat/@lon), else its last fix in the 10 min
-- before the end. To-school trips only; to the guardians of the children who boarded (not voided), once per trip.
INSERT INTO notifications (tenant_id, guardian_id, event, channel, title, body, data, dedupe_key)
SELECT DISTINCT t.tenant_id, sg.guardian_id, 'arrived_school', 'push', 'Reached school',
       v.label || ' reached school at ' || to_char(t.ended_at AT TIME ZONE 'Asia/Kolkata', 'FMHH12:MI AM'),
       jsonb_build_object('screen', 'home', 'trip_id', t.id, 'at', t.ended_at, 'bus', v.label),
       'arrived_school:' || t.id || ':' || sg.guardian_id
FROM trips t
JOIN routes r   ON r.tenant_id = t.tenant_id AND r.id = t.route_id AND r.direction = 'to_school'
JOIN campuses c ON c.tenant_id = r.tenant_id AND c.id = r.campus_id
JOIN vehicles v ON v.tenant_id = t.tenant_id AND v.id = t.vehicle_id
LEFT JOIN tenant_settings ts ON ts.tenant_id = t.tenant_id
JOIN LATERAL (SELECT x.lat, x.lon
              FROM (SELECT 0 AS pri, sqlc.narg(lat)::double precision AS lat, sqlc.narg(lon)::double precision AS lon
                    WHERE sqlc.narg(lat)::double precision IS NOT NULL AND sqlc.narg(lon)::double precision IS NOT NULL
                    UNION ALL
                    (SELECT 1, p.lat, p.lon FROM positions p
                     WHERE p.tenant_id = t.tenant_id AND p.vehicle_id = t.vehicle_id
                       AND p.at BETWEEN t.ended_at - interval '10 minutes' AND t.ended_at
                     ORDER BY p.at DESC LIMIT 1)) x
              ORDER BY x.pri LIMIT 1) e ON true
JOIN boardings b ON b.tenant_id = t.tenant_id AND b.trip_id = t.id AND b.kind = 'board' AND b.voided_at IS NULL
JOIN student_guardians sg ON sg.tenant_id = b.tenant_id AND sg.student_id = b.student_id AND sg.is_active
WHERE t.tenant_id = @tenant_id::bigint AND t.id = @trip_id::bigint AND t.status = 'completed'
  AND coalesce(ts.notify_arrived_school, true)
  AND 2 * 6371000 * asin(sqrt(power(sin(radians(c.lat - e.lat) / 2), 2)
        + cos(radians(e.lat)) * cos(radians(c.lat)) * power(sin(radians(c.lon - e.lon) / 2), 2))) <= c.geofence_m
ON CONFLICT (tenant_id, dedupe_key) DO NOTHING;

-- name: TripCommandsDue :many
-- Ingest → trip follow-up: trips started or ended since @since by anything but the unit itself, whose bus has an
-- installed unit that hasn't been sent that TRIP_START / TRIP_END yet (one per unit and trip, unit_commands_trip).
SELECT x.type, x.trip_id, x.route_id, x.unit_id, x.at
FROM (
    SELECT 'TRIP_START'::text AS type, t.id AS trip_id, t.route_id, u.id AS unit_id, t.started_at AS at
    FROM trips t
    JOIN bus_units u ON u.tenant_id = t.tenant_id AND u.vehicle_id = t.vehicle_id AND u.status = 'installed'
    WHERE t.status = 'started' AND t.started_by IS DISTINCT FROM 'unit' AND t.started_at > @since::timestamptz
    UNION ALL
    SELECT 'TRIP_END'::text, t.id, t.route_id, u.id, t.ended_at
    FROM trips t
    JOIN bus_units u ON u.tenant_id = t.tenant_id AND u.vehicle_id = t.vehicle_id AND u.status = 'installed'
    WHERE t.ended_at > @since::timestamptz AND t.status = 'completed' AND t.ended_by IS DISTINCT FROM 'unit'
      AND (t.unit_id IS NULL OR t.unit_id = u.id) -- a unit swapped in after the trip ended never ran it (M6.3)
) x
WHERE NOT EXISTS (SELECT 1 FROM unit_commands c
                  WHERE c.unit_id = x.unit_id AND c.cmd->>'type' = x.type AND c.cmd->'p'->>'trip' = x.trip_id::text)
ORDER BY x.at, x.trip_id
LIMIT 200;

-- name: EnqueueTripCommand :execrows
-- Ingest → trip follow-up: the trip's TRIP_START/TRIP_END for the unit, once (a second ingest or tick adds nothing).
INSERT INTO unit_commands (unit_id, cmd)
VALUES (@unit_id::bigint, @cmd::jsonb)
ON CONFLICT (unit_id, (cmd->>'type'), (cmd->'p'->>'trip')) WHERE cmd->>'type' IN ('TRIP_START','TRIP_END')
DO NOTHING;

-- name: NoTripEventsToRecheck :many
-- Ingest → trip follow-up (M4.2, M8R.26): TAP/DOOR stored as no_trip, and non-campus/non-empty SCAN stored with
-- trip_id null, since @since that a started trip now takes (docs/05 §3): the bus's trip of the event's IST day (or
-- the day before) whose window holds it — from 30 min before the route's planned start (or the start, if earlier) to
-- the trip's end — and no earlier trip of the bus ended after it. Campus scans (camp/dep) stay in AttachCampusScans.
-- Oldest first.
SELECT e.id, e.tenant_id, e.unit_id, e.vehicle_id::bigint AS vehicle_id, e.seq, e.kind, e.at, e.lat, e.lon, e.d,
       e.scan_cards, e.source_key, tr.id AS trip_id, tr.route_id, tr.direction, tr.started_at
FROM unit_events e
JOIN LATERAL (
    SELECT t.id, t.route_id, r.direction, t.started_at
    FROM trips t
    JOIN routes r ON r.tenant_id = t.tenant_id AND r.id = t.route_id
    WHERE t.tenant_id = e.tenant_id AND t.vehicle_id = e.vehicle_id AND t.status IN ('started', 'completed')
      AND t.service_date BETWEEN (e.at AT TIME ZONE 'Asia/Kolkata')::date - 1 AND (e.at AT TIME ZONE 'Asia/Kolkata')::date
      AND e.at >= LEAST(t.started_at,
                        ((t.service_date + r.planned_start) AT TIME ZONE 'Asia/Kolkata') - interval '30 minutes')
      AND (t.ended_at IS NULL OR e.at <= t.ended_at)
      AND NOT EXISTS (SELECT 1 FROM trips p
                      WHERE p.tenant_id = t.tenant_id AND p.vehicle_id = t.vehicle_id AND p.id <> t.id
                        AND p.started_at < t.started_at AND p.ended_at > e.at)
    ORDER BY t.started_at DESC, t.id DESC
    LIMIT 1
) tr ON true
WHERE e.at >= @since::timestamptz AND e.vehicle_id IS NOT NULL
  AND (
      (e.kind IN ('TAP', 'DOOR') AND e.result = 'no_trip')
      OR (e.kind = 'SCAN' AND e.trip_id IS NULL AND e.result = 'scan'
          AND coalesce(e.d->>'why', '') NOT IN ('camp', 'dep', 'empty'))
  )
ORDER BY e.at, e.id
LIMIT 200;

-- name: AttachCampusScans :execrows
-- Ingest → trip follow-up (M8R.13; human decision 2026-12-22): campus scans (why camp / dep) read before the
-- from-school trip started, stored with no trip, join that trip's departure list once it starts — the bus's
-- from-school trip whose window holds the scan (as NoTripTapsToRecheck: from 30 min before the route's planned start,
-- or the start if earlier, to the trip's end; no earlier trip of the bus ended after it). Only the list: no boarding.
-- The scan gets the trip's id too (M8R.13a), so later rounds don't read it again. Idempotent (one row per trip and
-- scan); counts the scans attached.
WITH c AS (
    SELECT e.tenant_id, tr.id AS trip_id, e.d->>'why' AS kind, e.id AS event_id, e.at, s.ids, s.unknown,
           e.scan_cards IS NOT NULL AS known
    FROM unit_events e
    JOIN LATERAL (
        SELECT t.id
        FROM trips t
        JOIN routes r ON r.tenant_id = t.tenant_id AND r.id = t.route_id AND r.direction = 'from_school'
        WHERE t.tenant_id = e.tenant_id AND t.vehicle_id = e.vehicle_id AND t.status IN ('started', 'completed')
          AND t.service_date BETWEEN (e.at AT TIME ZONE 'Asia/Kolkata')::date - 1 AND (e.at AT TIME ZONE 'Asia/Kolkata')::date
          AND e.at >= LEAST(t.started_at,
                            ((t.service_date + r.planned_start) AT TIME ZONE 'Asia/Kolkata') - interval '30 minutes')
          AND (t.ended_at IS NULL OR e.at <= t.ended_at)
          AND NOT EXISTS (SELECT 1 FROM trips p
                          WHERE p.tenant_id = t.tenant_id AND p.vehicle_id = t.vehicle_id AND p.id <> t.id
                            AND p.started_at < t.started_at AND p.ended_at > e.at)
        ORDER BY t.started_at DESC, t.id DESC
        LIMIT 1
    ) tr ON true
    CROSS JOIN LATERAL (
        SELECT coalesce(array_agg(DISTINCT x.student_id ORDER BY x.student_id)
                        FILTER (WHERE x.student_id IS NOT NULL), '{}')::bigint[] AS ids,
               (count(*) FILTER (WHERE x.student_id IS NULL))::int AS unknown
        FROM (SELECT (SELECT rc.student_id FROM rfid_cards rc
                      WHERE rc.tenant_id = e.tenant_id AND rc.uid = u.uid AND rc.issued_at <= e.at
                        AND (rc.revoked_at IS NULL OR rc.revoked_at > e.at)
                      ORDER BY rc.issued_at DESC LIMIT 1) AS student_id
              FROM unnest(coalesce(e.scan_cards,
                                   ARRAY(SELECT jsonb_array_elements_text(coalesce(e.d->'in', '[]'::jsonb))))) AS u(uid)
             ) x
    ) s
    WHERE e.kind = 'SCAN' AND e.result = 'scan' AND e.trip_id IS NULL AND e.d->>'why' IN ('camp', 'dep')
      AND e.at >= @since::timestamptz AND e.vehicle_id IS NOT NULL
), listed AS (
    INSERT INTO trip_scan_lists (tenant_id, trip_id, kind, event_id, at, student_ids, unknown_cards, known)
    SELECT tenant_id, trip_id, kind, event_id, at, ids, unknown, known FROM c
    ON CONFLICT (tenant_id, trip_id, event_id) DO NOTHING
)
UPDATE unit_events u SET trip_id = c.trip_id
FROM c
WHERE u.tenant_id = c.tenant_id AND u.id = c.event_id AND u.trip_id IS NULL;

-- name: LockNoTripEvent :one
-- Ingest → re-check, one tx per event: the event is still undecided (a second ingest or tick did nothing to it yet).
SELECT id FROM unit_events
WHERE tenant_id = @tenant_id::bigint AND id = @id::bigint
  AND (
      (kind IN ('TAP', 'DOOR') AND result = 'no_trip')
      OR (kind = 'SCAN' AND trip_id IS NULL AND result = 'scan'
          AND coalesce(d->>'why', '') NOT IN ('camp', 'dep', 'empty'))
  )
FOR UPDATE;

-- name: EndStaleTrips :many
-- Worker, 00:30 IST: trips of earlier days still running are completed (ended_by auto) at the bus's last moving fix
-- on the trip (speed ≥ 5 km/h, positions stamped with it), or at their start without one (docs/05 §1).
UPDATE trips t
SET status = 'completed', ended_by = 'auto', version = t.version + 1,
    ended_at = GREATEST(t.started_at,
        coalesce((SELECT max(p.at) FROM positions p
                  WHERE p.tenant_id = t.tenant_id AND p.vehicle_id = t.vehicle_id AND p.trip_id = t.id
                    AND p.speed_kmh >= 5 AND p.at >= t.started_at AND p.at < @now::timestamptz),
                 t.started_at))
WHERE t.status = 'started' AND t.service_date < @today::date
RETURNING t.tenant_id, t.id;
