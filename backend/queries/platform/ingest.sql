-- Ingest pipeline (M3.2): stores what bus units publish. Platform pool (BYPASSRLS): the tenant, unit and bus come
-- from bus_units (invariant 1) and every query names the tenant.

-- name: InsertPositions :one
-- Ingest → telemetry batch: one row per fix, stamped with the unit's school and bus as bus_units has them now (a
-- session can outlive a reallocation; a unit no longer in this school stores nothing). A replayed journal must not
-- carry a previous school's or bus's positions: fixes from before allocated_at are refused (counted), fixes from
-- before installed_at are kept for the school without bus or trip. The trip is kept only on the bus it was looked up
-- for. A resent batch inserts nothing new: the key is (unit, time, seq). Every stored fix's `at` must have a daily
-- partition, or the statement fails as a whole.
WITH u AS (
    SELECT id, tenant_id, vehicle_id, allocated_at, installed_at FROM bus_units
    WHERE id = @unit_id::bigint AND tenant_id = @tenant_id::bigint AND status IN ('allocated', 'installed')
), ins AS (
    INSERT INTO positions (tenant_id, unit_id, vehicle_id, trip_id, seq, at, lat, lon, speed_kmh, heading, sats, hdop,
                           ign)
    SELECT u.tenant_id, u.id,
           CASE WHEN f.at >= u.installed_at THEN u.vehicle_id END,
           CASE WHEN f.at >= u.installed_at AND u.vehicle_id IS NOT DISTINCT FROM sqlc.narg(vehicle_id)::bigint
                THEN sqlc.narg(trip_id)::bigint END,
           f.s, f.at, f.la, f.lo, f.sp, f.hd, f.sa, f.hp, f.ig
    FROM u
    CROSS JOIN jsonb_to_recordset(@fixes::jsonb)
         AS f(s bigint, at timestamptz, la double precision, lo double precision, sp real, hd smallint, sa smallint,
              hp real, ig boolean)
    WHERE f.at >= u.allocated_at
    ON CONFLICT (unit_id, at, seq) DO NOTHING
)
SELECT EXISTS (SELECT 1 FROM u) AS found,
       (SELECT vehicle_id FROM u) AS vehicle_id,
       (SELECT installed_at FROM u) AS installed_at,
       (SELECT count(*) FROM u CROSS JOIN jsonb_to_recordset(@fixes::jsonb) AS c(at timestamptz)
        WHERE u.allocated_at IS NULL OR c.at < u.allocated_at)::int AS before_allocation;

-- name: NotifyLive :exec
-- Ingest → live map: tells the api about a bus's newest fix or online change (docs/02 §1). Sent inside the write
-- transaction, so listeners only hear about what was committed.
SELECT pg_notify('sf_live', @payload::text);

-- name: StartedTripForVehicle :one
-- Ingest → telemetry: the bus's running trip, stamped on its positions and live row (none → no row). since = the IST
-- date before today, so a trip running past midnight still counts and trips_today narrows the scan.
SELECT id FROM trips
WHERE tenant_id = @tenant_id::bigint AND vehicle_id = @vehicle_id::bigint AND status = 'started'
  AND service_date >= @since::date
ORDER BY started_at DESC NULLS LAST, id DESC
LIMIT 1;

-- name: SaveUnitStatus :execrows
-- Ingest → status (birth/health): the unit's last status document and firmware. 0 rows = the unit was moved to
-- stock/repair/retired or another school since it connected; the message is dropped.
UPDATE bus_units
SET last_status = @status::jsonb, last_seen_at = GREATEST(last_seen_at, @at::timestamptz),
    fw_version = COALESCE(sqlc.narg(fw_version)::text, fw_version)
WHERE id = @unit_id::bigint AND tenant_id = @tenant_id::bigint AND status IN ('allocated', 'installed');

-- name: MarkUnitOffline :execrows
-- Ingest → unit disconnected (or sent online:false): keeps the last health fields, flips online.
UPDATE bus_units
SET last_status = COALESCE(last_status, '{"v":1}'::jsonb) || '{"online":false}'::jsonb
WHERE id = @unit_id::bigint AND tenant_id = @tenant_id::bigint AND status IN ('allocated', 'installed');

-- name: MarkUnitOnline :execrows
-- Ingest → the first message of a unit not known to be online here (after a disconnect, a sweep or a restart): any
-- message counts — status, telemetry with or without fixes, ack (M8R.12; a Rev R unit sends no fixes). Keeps the
-- last health fields, flips online.
UPDATE bus_units
SET last_status = COALESCE(last_status, '{"v":1}'::jsonb) || '{"online":true}'::jsonb,
    last_seen_at = GREATEST(last_seen_at, @at::timestamptz)
WHERE id = @unit_id::bigint AND tenant_id = @tenant_id::bigint AND status IN ('allocated', 'installed');

-- name: SweepOfflineUnits :many
-- Ingest → every minute, with SweepOfflineVehicles: units shown online that have no open connection here go
-- offline (M8R.12: a bus's online state is its installed unit's). Cross-tenant by design; the rows name their school.
UPDATE bus_units
SET last_status = last_status || '{"online":false}'::jsonb
WHERE status IN ('allocated', 'installed') AND last_status->>'online' = 'true'
  AND id <> ALL(coalesce(@connected::bigint[], '{}'::bigint[]))
RETURNING id;

-- name: TouchUnitsSeen :execrows
-- Ingest → every 30 s: last_seen_at for the units heard from since the last round (never moves backwards).
UPDATE bus_units u
SET last_seen_at = GREATEST(u.last_seen_at, s.at)
FROM jsonb_to_recordset(@seen::jsonb) AS s(tenant_id bigint, unit_id bigint, at timestamptz)
WHERE u.id = s.unit_id AND u.tenant_id = s.tenant_id;

-- name: UpsertVehicleLive :execrows
-- Ingest → every 30 s: the latest state of each bus that changed, so a restarted api/ingest starts warm. An older
-- state never overwrites a newer one.
INSERT INTO vehicle_live AS l (tenant_id, vehicle_id, unit_id, trip_id, at, lat, lon, speed_kmh, heading, online)
SELECT v.tenant_id, v.vehicle_id, v.unit_id, v.trip_id, v.at, v.la, v.lo, v.sp, v.hd, v.online
FROM jsonb_to_recordset(@rows::jsonb)
     AS v(tenant_id bigint, vehicle_id bigint, unit_id bigint, trip_id bigint, at timestamptz,
          la double precision, lo double precision, sp real, hd smallint, online boolean)
ORDER BY v.tenant_id, v.vehicle_id
ON CONFLICT (tenant_id, vehicle_id) DO UPDATE
SET unit_id = EXCLUDED.unit_id, trip_id = EXCLUDED.trip_id, at = EXCLUDED.at, lat = EXCLUDED.lat,
    lon = EXCLUDED.lon, speed_kmh = EXCLUDED.speed_kmh, heading = EXCLUDED.heading, online = EXCLUDED.online
WHERE l.at <= EXCLUDED.at;

-- name: EnsurePositionPartitions :exec
-- Ingest start and hourly, worker retention round: yesterday's, today's and the next 7 days' position partitions
-- exist (idempotent).
SELECT ensure_position_partitions(7);

-- name: InsertUnitReject :exec
-- Ingest → a refused unit message: kept raw for replay (it may hold taps or SOS, invariant 5).
INSERT INTO unit_rejects (unit_id, channel, reason, location, payload, received_at)
VALUES (@unit_id::bigint, @channel::text, @reason::text, sqlc.narg(location)::text, @payload::bytea,
        @received_at::timestamptz);

-- name: SweepOfflineVehicles :many
-- Ingest → every minute: buses shown online whose unit has no open connection here (a unit that disconnected
-- before ingest knew it, e.g. after a restart, or a connection closed without OnDisconnect) go offline. The unit
-- must still be the bus's installed unit to count. Cross-tenant by design; the rows name their school.
UPDATE vehicle_live l
SET online = false
WHERE l.online
  AND NOT EXISTS (SELECT 1 FROM bus_units u
                  WHERE u.id = l.unit_id AND u.tenant_id = l.tenant_id AND u.vehicle_id = l.vehicle_id
                    AND u.status = 'installed' AND u.id = ANY(@connected::bigint[]))
RETURNING l.tenant_id, l.vehicle_id, l.unit_id, l.trip_id, l.at, l.lat, l.lon, l.speed_kmh, l.heading;
