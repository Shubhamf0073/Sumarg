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
-- Unit TRIP_END (by unit) / a new unit TRIP_START (by auto): the running trip ends at the event's time, never
-- before it started.
UPDATE trips SET status = 'completed', ended_at = @at::timestamptz, ended_by = @ended_by::text, version = version + 1
WHERE tenant_id = @tenant_id::bigint AND id = @id::bigint AND status = 'started' AND started_at <= @at::timestamptz
RETURNING id;

-- name: StartTripByUnit :one
-- Unit TRIP_START: the scheduled trip runs from the event's time (started_by unit). No inspection gate: the bus is
-- already moving with children on it (docs/05 §1).
UPDATE trips SET status = 'started', started_at = @at::timestamptz, started_by = 'unit', version = version + 1
WHERE tenant_id = @tenant_id::bigint AND id = @id::bigint AND status = 'scheduled'
RETURNING id;

-- name: NotifyTripsPlatform :exec
-- A trip started or ended in this tx: wakes ingest's trip follow-up (commands, no_trip re-check) on commit.
SELECT pg_notify('sf_trips', '');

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

-- name: NoTripTapsToRecheck :many
-- Ingest → trip follow-up: TAPs stored as no_trip since @since that a started trip now takes (docs/05 §3): the
-- bus's trip of the tap's IST day (or the day before) whose window holds the tap — from 30 min before the route's
-- planned start (or the start, if earlier) to the trip's end — and no earlier trip of the bus ended after the tap.
-- Oldest first.
SELECT e.id, e.tenant_id, e.unit_id, e.vehicle_id::bigint AS vehicle_id, e.seq, e.at, e.lat, e.lon, e.d,
       e.source_key, tr.id AS trip_id, tr.route_id
FROM unit_events e
JOIN LATERAL (
    SELECT t.id, t.route_id
    FROM trips t
    JOIN routes r ON r.tenant_id = t.tenant_id AND r.id = t.route_id
    WHERE t.tenant_id = e.tenant_id AND t.vehicle_id = e.vehicle_id AND t.status IN ('started', 'completed')
      AND t.service_date BETWEEN (e.at AT TIME ZONE 'Asia/Kolkata')::date - 1 AND (e.at AT TIME ZONE 'Asia/Kolkata')::date
      AND e.at >= LEAST(t.started_at,
                        ((t.service_date + r.planned_start) AT TIME ZONE 'Asia/Kolkata') - interval '30 minutes')
      AND (t.ended_at IS NULL OR e.at <= t.ended_at)
      AND NOT EXISTS (SELECT 1 FROM trips p
                      WHERE p.tenant_id = t.tenant_id AND p.vehicle_id = t.vehicle_id AND p.id <> t.id
                        AND p.started_at < t.started_at AND p.ended_at >= e.at)
    ORDER BY t.started_at DESC, t.id DESC
    LIMIT 1
) tr ON true
WHERE e.kind = 'TAP' AND e.result = 'no_trip' AND e.at >= @since::timestamptz AND e.vehicle_id IS NOT NULL
ORDER BY e.at, e.id
LIMIT 200;

-- name: LockNoTripTap :one
-- Ingest → re-check, one tx per tap: the tap is still no_trip (a second ingest or tick did nothing to it yet).
SELECT id FROM unit_events
WHERE tenant_id = @tenant_id::bigint AND id = @id::bigint AND result = 'no_trip'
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
