-- Trip stops (M4.2b, docs/05 §5): when a running trip's bus arrives at and leaves each stop, the stops a completed
-- trip never reached, and the learned offsets ETA uses. Platform pool (BYPASSRLS): every query names the tenant or
-- joins on the row's own tenant_id.

-- name: TripStopsForDetect :many
-- Ingest → stop detection, once per running trip (and after a restart): the trip's start and the active stops of its
-- route in order with their geofence, offset (learned, else planned) and what is already recorded. No rows = the trip
-- isn't this bus's started trip.
SELECT t.started_at, st.id, st.seq, st.lat, st.lon, st.radius_m,
       COALESCE(st.learned_offset_s, st.planned_offset_s)::integer AS offset_s, ts.arrived_at, ts.departed_at
FROM trips t
JOIN stops st ON st.tenant_id = t.tenant_id AND st.route_id = t.route_id AND st.is_active
LEFT JOIN trip_stops ts ON ts.tenant_id = t.tenant_id AND ts.trip_id = t.id AND ts.stop_id = st.id
WHERE t.tenant_id = @tenant_id::bigint AND t.id = @trip_id::bigint AND t.vehicle_id = @vehicle_id::bigint
  AND t.status = 'started' AND t.started_at IS NOT NULL
ORDER BY st.seq;

-- name: UpsertTripStops :execrows
-- Ingest → stop detection, in the positions' transaction: arrivals/departures seen in a batch. The first arrival and
-- the first departure win (a resent or late batch never moves them later); an arrival clears skipped. Only stops of
-- the trip's own route, on the trip's bus, in its school are written, and only within the trip's own time (the
-- pipeline's trip cache can lag an end by seconds).
INSERT INTO trip_stops AS ts (tenant_id, trip_id, stop_id, arrived_at, departed_at)
SELECT t.tenant_id, t.id, st.id, v.arrived_at, v.departed_at
FROM jsonb_to_recordset(@visits::jsonb) AS v(stop_id bigint, arrived_at timestamptz, departed_at timestamptz)
JOIN trips t ON t.tenant_id = @tenant_id::bigint AND t.id = @trip_id::bigint AND t.vehicle_id = @vehicle_id::bigint
JOIN stops st ON st.tenant_id = t.tenant_id AND st.route_id = t.route_id AND st.id = v.stop_id
WHERE t.started_at IS NOT NULL AND COALESCE(v.arrived_at, v.departed_at) >= t.started_at
  AND (t.ended_at IS NULL OR COALESCE(v.arrived_at, v.departed_at) <= t.ended_at)
ORDER BY st.id
ON CONFLICT (tenant_id, trip_id, stop_id) DO UPDATE
SET arrived_at  = LEAST(ts.arrived_at, EXCLUDED.arrived_at),
    departed_at = LEAST(ts.departed_at, EXCLUDED.departed_at),
    skipped     = ts.skipped AND EXCLUDED.arrived_at IS NULL AND ts.arrived_at IS NULL;

-- name: MarkSkippedStops :execrows
-- Ingest → trip follow-up: the active stops a trip completed since @since never reached are skipped (once; trips
-- ended by the app, the unit or auto alike). trips_ended narrows the scan.
INSERT INTO trip_stops AS ts (tenant_id, trip_id, stop_id, skipped)
SELECT t.tenant_id, t.id, st.id, true
FROM trips t
JOIN stops st ON st.tenant_id = t.tenant_id AND st.route_id = t.route_id AND st.is_active
WHERE t.ended_at > @since::timestamptz AND t.status = 'completed'
  AND NOT EXISTS (SELECT 1 FROM trip_stops x
                  WHERE x.tenant_id = t.tenant_id AND x.trip_id = t.id AND x.stop_id = st.id
                    AND (x.arrived_at IS NOT NULL OR x.skipped))
ORDER BY t.tenant_id, t.id, st.id
ON CONFLICT (tenant_id, trip_id, stop_id) DO UPDATE SET skipped = true
WHERE ts.arrived_at IS NULL AND NOT ts.skipped;

-- name: LearnStopOffsets :execrows
-- Worker → nightly (docs/05 §5): each stop's learned_offset_s = the median of (arrival − trip start) over its last 10
-- arrivals on completed trips of its route (dated @since or later: 60 days); NULL (planned offset applies) until 3 exist. One
-- statement for every school, each stop with its own tenant's trips; only changed stops are written.
WITH recent AS (
    SELECT ts.tenant_id, ts.stop_id,
           GREATEST(0, extract(epoch FROM ts.arrived_at - t.started_at)) AS off,
           row_number() OVER (PARTITION BY ts.tenant_id, ts.stop_id ORDER BY t.started_at DESC, t.id DESC) AS rn
    FROM trip_stops ts
    JOIN trips t ON t.tenant_id = ts.tenant_id AND t.id = ts.trip_id
    JOIN stops st ON st.tenant_id = ts.tenant_id AND st.id = ts.stop_id AND st.route_id = t.route_id
    WHERE t.status = 'completed' AND t.started_at IS NOT NULL AND ts.arrived_at IS NOT NULL
      AND t.service_date >= @since::date
), learned AS (
    SELECT tenant_id, stop_id, count(*) AS n,
           percentile_cont(0.5) WITHIN GROUP (ORDER BY off) AS med
    FROM recent
    WHERE rn <= 10
    GROUP BY tenant_id, stop_id
), want AS (
    SELECT st.tenant_id, st.id,
           CASE WHEN l.n >= 3 THEN LEAST(round(l.med), 2147483647)::integer END AS v
    FROM stops st
    LEFT JOIN learned l ON l.tenant_id = st.tenant_id AND l.stop_id = st.id
)
UPDATE stops s
SET learned_offset_s = w.v
FROM want w
WHERE s.tenant_id = w.tenant_id AND s.id = w.id AND s.learned_offset_s IS DISTINCT FROM w.v;
