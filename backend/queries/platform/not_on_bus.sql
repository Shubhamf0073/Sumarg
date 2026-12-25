-- Ingest → M8R.14 "not on the bus" judgment and clearance (docs/05 §3, docs/09 V22). Platform pool (BYPASSRLS):
-- every query names the tenant explicitly (tenant-wide sweep queries return t.tenant_id and never mutate cross-tenant).
-- Advisory lock key space 4 (locks.TenantNotOnBus) is taken strictly after spaces 1–3, never before.

-- name: LockTenantNotOnBus :exec
-- Ingest → M8R.14: serialises a school's not_on_bus judgment and clearance. Key space 4, key = tenant id mod 2^31−1
-- (Go: locks.TenantNotOnBus).
SELECT pg_advisory_xact_lock(4, @lock_key::int);

-- name: ToSchoolTripsToJudge :many
-- Ingest → trip follow-up: to-school trips completed since @since on their own IST service day (skips next-day 00:30
-- stale sweeps) with attendance evidence (so a dead/uninstalled unit never mass-marks a route absent) and no
-- not_on_bus alert yet. One statement for every school; trips_ended narrows the scan.
SELECT t.tenant_id, t.id
FROM trips t
JOIN routes r ON r.tenant_id = t.tenant_id AND r.id = t.route_id AND r.direction = 'to_school'
WHERE t.status = 'completed' AND t.ended_at > @since::timestamptz
  AND (t.ended_at AT TIME ZONE 'Asia/Kolkata')::date = t.service_date
  AND t.not_on_bus_judged_at IS NULL
  AND NOT EXISTS (SELECT 1 FROM alerts a WHERE a.tenant_id = t.tenant_id AND a.source_key = 'not_on_bus:' || t.id)
  AND (
      EXISTS (SELECT 1 FROM trip_scan_lists sl
              WHERE sl.tenant_id = t.tenant_id AND sl.trip_id = t.id
                AND (sl.known OR cardinality(sl.student_ids) > 0))
      OR EXISTS (SELECT 1 FROM boardings b WHERE b.tenant_id = t.tenant_id AND b.trip_id = t.id AND b.voided_at IS NULL)
      OR EXISTS (SELECT 1 FROM unit_events e
                 WHERE e.tenant_id = t.tenant_id AND e.trip_id = t.id AND e.kind = 'SCAN' AND e.d->>'why' = 'empty')
      OR EXISTS (SELECT 1 FROM alerts la
                 WHERE la.tenant_id = t.tenant_id AND la.trip_id = t.id AND la.kind = 'left_on_bus')
  )
ORDER BY t.tenant_id, t.id;

-- name: FromSchoolTripsToJudge :many
-- Ingest → trip follow-up (after AttachCampusScans): from-school trips started or completed since @since on their
-- own IST service day, ready to judge (>= 3 camp/dep lists, OR dep list + post-dep moving scan, OR completed with
-- scan/boarding evidence), and no not_on_bus alert yet.
SELECT t.tenant_id, t.id
FROM trips t
JOIN routes r ON r.tenant_id = t.tenant_id AND r.id = t.route_id AND r.direction = 'from_school'
WHERE t.started_at IS NOT NULL
  AND (
      (t.status = 'started' AND t.service_date = @day::date)
      OR (t.status = 'completed' AND t.ended_at > @since::timestamptz
          AND (t.ended_at AT TIME ZONE 'Asia/Kolkata')::date = t.service_date)
  )
  AND t.not_on_bus_judged_at IS NULL
  AND NOT EXISTS (SELECT 1 FROM alerts a WHERE a.tenant_id = t.tenant_id AND a.source_key = 'not_on_bus:' || t.id)
  AND (
      (
          (SELECT count(*) FROM trip_scan_lists sl
           WHERE sl.tenant_id = t.tenant_id AND sl.trip_id = t.id AND sl.kind IN ('camp', 'dep')) >= 3
          AND EXISTS (SELECT 1 FROM trip_scan_lists d
                      WHERE d.tenant_id = t.tenant_id AND d.trip_id = t.id AND d.kind = 'dep')
      )
      OR EXISTS (
          SELECT 1 FROM trip_scan_lists dep
          JOIN unit_events mv ON mv.tenant_id = t.tenant_id AND mv.trip_id = t.id AND mv.kind = 'SCAN'
                             AND mv.result = 'scan'
                             AND coalesce(mv.d->>'why', '') NOT IN ('camp', 'dep', 'empty')
                             AND mv.at >= dep.at
          WHERE dep.tenant_id = t.tenant_id AND dep.trip_id = t.id AND dep.kind = 'dep'
      )
      OR (
          t.status = 'completed' AND (
              EXISTS (SELECT 1 FROM trip_scan_lists sl
                      WHERE sl.tenant_id = t.tenant_id AND sl.trip_id = t.id
                        AND (sl.known OR cardinality(sl.student_ids) > 0))
              OR EXISTS (SELECT 1 FROM boardings b
                         WHERE b.tenant_id = t.tenant_id AND b.trip_id = t.id AND b.voided_at IS NULL)
          )
      )
  )
ORDER BY t.tenant_id, t.id;

-- name: TripNotOnBusReady :one
-- Ingest → M8R.14 (under LockTenantNotOnBus): re-verifies that one trip is eligible and ready to judge now, and
-- returns its metadata and judged_at (t.ended_at if completed, else @now). No row = not ready or already judged.
SELECT t.id, t.vehicle_id, r.direction, t.service_date,
       coalesce(t.ended_at, @now::timestamptz)::timestamptz AS judged_at
FROM trips t
JOIN routes r ON r.tenant_id = t.tenant_id AND r.id = t.route_id
WHERE t.tenant_id = @tenant_id::bigint AND t.id = @trip_id::bigint
  AND t.started_at IS NOT NULL
  AND (coalesce(t.ended_at, @now::timestamptz) AT TIME ZONE 'Asia/Kolkata')::date = t.service_date
  AND t.not_on_bus_judged_at IS NULL
  AND NOT EXISTS (SELECT 1 FROM alerts a WHERE a.tenant_id = t.tenant_id AND a.source_key = 'not_on_bus:' || t.id)
  AND (
      (r.direction = 'to_school' AND t.status = 'completed' AND (
          EXISTS (SELECT 1 FROM trip_scan_lists sl
                  WHERE sl.tenant_id = t.tenant_id AND sl.trip_id = t.id
                    AND (sl.known OR cardinality(sl.student_ids) > 0))
          OR EXISTS (SELECT 1 FROM boardings b
                     WHERE b.tenant_id = t.tenant_id AND b.trip_id = t.id AND b.voided_at IS NULL)
          OR EXISTS (SELECT 1 FROM unit_events e
                     WHERE e.tenant_id = t.tenant_id AND e.trip_id = t.id AND e.kind = 'SCAN' AND e.d->>'why' = 'empty')
          OR EXISTS (SELECT 1 FROM alerts la
                     WHERE la.tenant_id = t.tenant_id AND la.trip_id = t.id AND la.kind = 'left_on_bus')
      ))
      OR (r.direction = 'from_school' AND t.status IN ('started', 'completed') AND (
          (
              (SELECT count(*) FROM trip_scan_lists sl
               WHERE sl.tenant_id = t.tenant_id AND sl.trip_id = t.id AND sl.kind IN ('camp', 'dep')) >= 3
              AND EXISTS (SELECT 1 FROM trip_scan_lists d
                          WHERE d.tenant_id = t.tenant_id AND d.trip_id = t.id AND d.kind = 'dep')
          )
          OR EXISTS (
              SELECT 1 FROM trip_scan_lists dep
              JOIN unit_events mv ON mv.tenant_id = t.tenant_id AND mv.trip_id = t.id AND mv.kind = 'SCAN'
                                 AND mv.result = 'scan'
                                 AND coalesce(mv.d->>'why', '') NOT IN ('camp', 'dep', 'empty')
                                 AND mv.at >= dep.at
              WHERE dep.tenant_id = t.tenant_id AND dep.trip_id = t.id AND dep.kind = 'dep'
          )
          OR (t.status = 'completed' AND (
              EXISTS (SELECT 1 FROM trip_scan_lists sl
                      WHERE sl.tenant_id = t.tenant_id AND sl.trip_id = t.id
                        AND (sl.known OR cardinality(sl.student_ids) > 0))
              OR EXISTS (SELECT 1 FROM boardings b
                         WHERE b.tenant_id = t.tenant_id AND b.trip_id = t.id AND b.voided_at IS NULL)
          ))
      ))
  );

-- name: MissingStudentsForTrip :many
-- Ingest → M8R.14: active transport students assigned to the trip's route in its direction, NOT declared absent
-- for that day and direction, and NOT found on any of the school's buses for (service_date, direction) across
-- non-voided boardings, trip_scan_lists, or same-window non-opposite-trip no_trip card reads.
SELECT s.id
FROM trips t
JOIN routes r ON r.tenant_id = t.tenant_id AND r.id = t.route_id
JOIN students s ON s.tenant_id = t.tenant_id AND s.status = 'active' AND s.transport
               AND CASE r.direction WHEN 'to_school' THEN s.to_route_id ELSE s.from_route_id END = r.id
WHERE t.tenant_id = @tenant_id::bigint AND t.id = @trip_id::bigint
  AND NOT EXISTS (
      SELECT 1 FROM absences ab
      WHERE ab.tenant_id = t.tenant_id AND ab.student_id = s.id AND ab.on_date = t.service_date
        AND ab.direction IN (r.direction, 'both') AND ab.cancelled_at IS NULL
  )
  AND NOT EXISTS (
      SELECT 1 FROM boardings b
      JOIN trips bt ON bt.tenant_id = b.tenant_id AND bt.id = b.trip_id
      JOIN routes br ON br.tenant_id = bt.tenant_id AND br.id = bt.route_id
      WHERE b.tenant_id = t.tenant_id AND b.student_id = s.id AND b.voided_at IS NULL
        AND bt.service_date = t.service_date AND br.direction = r.direction
  )
  AND NOT EXISTS (
      SELECT 1 FROM trip_scan_lists sl
      JOIN trips st ON st.tenant_id = sl.tenant_id AND st.id = sl.trip_id
      JOIN routes sr ON sr.tenant_id = st.tenant_id AND sr.id = st.route_id
      WHERE sl.tenant_id = t.tenant_id AND sl.student_ids @> ARRAY[s.id]::bigint[]
        AND st.service_date = t.service_date AND sr.direction = r.direction
  )
  AND NOT EXISTS (
      SELECT 1 FROM unit_events e
      WHERE e.tenant_id = t.tenant_id AND e.vehicle_id IS NOT NULL AND e.trip_id IS NULL
        AND e.kind IN ('DOOR', 'TAP', 'SCAN')
        AND (e.at AT TIME ZONE 'Asia/Kolkata')::date = t.service_date
        AND e.at >= ((t.service_date + r.planned_start) AT TIME ZONE 'Asia/Kolkata') - interval '30 minutes'
        AND e.at <= @window_end::timestamptz
        AND NOT EXISTS (
            SELECT 1 FROM trips ot
            JOIN routes orr ON orr.tenant_id = ot.tenant_id AND orr.id = ot.route_id
            WHERE ot.tenant_id = e.tenant_id AND ot.vehicle_id = e.vehicle_id
              AND orr.direction <> r.direction
              AND ot.status IN ('started', 'completed')
              AND ot.started_at <= e.at
              AND (ot.ended_at IS NULL OR ot.ended_at >= e.at)
        )
        AND EXISTS (
            SELECT 1 FROM rfid_cards rc
            WHERE rc.tenant_id = e.tenant_id AND rc.student_id = s.id
              AND rc.issued_at <= e.at AND (rc.revoked_at IS NULL OR rc.revoked_at > e.at)
              AND (
                  (e.kind IN ('DOOR', 'TAP') AND e.result = 'no_trip' AND rc.uid = e.d->>'uid')
                  OR (e.kind = 'SCAN' AND coalesce(e.d->>'why', '') <> 'empty'
                      AND rc.uid = ANY(coalesce(e.scan_cards,
                          CASE WHEN jsonb_typeof(e.d->'in') = 'array'
                               THEN ARRAY(SELECT jsonb_array_elements_text(e.d->'in'))
                               ELSE '{}'::text[] END)))
              )
        )
  )
ORDER BY s.id;

-- name: MarkTripNotOnBusJudged :exec
-- Ingest → M8R.14 (under LockTenantNotOnBus): marks a trip judged even when zero students are missing, so clean
-- trips are evaluated at most once.
UPDATE trips SET not_on_bus_judged_at = @at::timestamptz
WHERE tenant_id = @tenant_id::bigint AND id = @trip_id::bigint AND not_on_bus_judged_at IS NULL;

-- name: InsertTripNotBoarded :exec
-- Ingest → M8R.14: records all missing students for a judged trip (idempotent).
INSERT INTO trip_not_boarded (tenant_id, trip_id, student_id, at)
SELECT @tenant_id::bigint, @trip_id::bigint, sid, @at::timestamptz
FROM unnest(@student_ids::bigint[]) AS sid
ON CONFLICT (tenant_id, trip_id, student_id) DO NOTHING;

-- name: InsertNotOnBusAlert :one
-- Ingest → M8R.14: raises one high not_on_bus alert per trip (source_key "not_on_bus:<trip>").
INSERT INTO alerts (tenant_id, kind, severity, vehicle_id, trip_id, student_id, at, details, source, source_key)
VALUES (@tenant_id::bigint, 'not_on_bus', 'high', @vehicle_id::bigint, @trip_id::bigint,
        sqlc.narg(student_id)::bigint, @at::timestamptz, @details::jsonb, 'system', @source_key::text)
ON CONFLICT (tenant_id, source_key) DO NOTHING
RETURNING id;

-- name: ClearOpenNotOnBusOnTrip :many
-- Ingest → M8R.14 clearance (read attached to @read_trip_id): clears open trip_not_boarded rows for @student_ids
-- on trips of the same service_date and direction. Run under LockTenantNotOnBus.
UPDATE trip_not_boarded nb
SET cleared_at = @read_at::timestamptz,
    cleared_vehicle_id = @read_vehicle_id::bigint,
    cleared_trip_id = @read_trip_id::bigint
FROM trips t
JOIN routes r ON r.tenant_id = t.tenant_id AND r.id = t.route_id
JOIN trips rt ON rt.tenant_id = @tenant_id::bigint AND rt.id = @read_trip_id::bigint
JOIN routes rr ON rr.tenant_id = rt.tenant_id AND rr.id = rt.route_id
WHERE nb.tenant_id = @tenant_id::bigint
  AND nb.student_id = ANY(@student_ids::bigint[])
  AND nb.cleared_at IS NULL
  AND t.tenant_id = nb.tenant_id AND t.id = nb.trip_id
  AND t.service_date = rt.service_date AND r.direction = rr.direction
RETURNING nb.trip_id, nb.student_id;

-- name: ClearOpenNotOnBusNoTrip :many
-- Ingest → M8R.14 clearance (no_trip read on @read_vehicle_id): clears open trip_not_boarded rows for @student_ids
-- on the same IST service_date within [planned_start - 30m, judged_at + 4h] when the reading bus was not running
-- an opposite-direction trip at @read_at. Run under LockTenantNotOnBus.
UPDATE trip_not_boarded nb
SET cleared_at = @read_at::timestamptz,
    cleared_vehicle_id = @read_vehicle_id::bigint,
    cleared_trip_id = NULL
FROM trips t
JOIN routes r ON r.tenant_id = t.tenant_id AND r.id = t.route_id
WHERE nb.tenant_id = @tenant_id::bigint
  AND nb.student_id = ANY(@student_ids::bigint[])
  AND nb.cleared_at IS NULL
  AND t.tenant_id = nb.tenant_id AND t.id = nb.trip_id
  AND t.service_date = @read_day::date
  AND @read_at::timestamptz >= ((t.service_date + r.planned_start) AT TIME ZONE 'Asia/Kolkata') - interval '30 minutes'
  AND @read_at::timestamptz <= nb.at + interval '4 hours'
  AND NOT EXISTS (
      SELECT 1 FROM trips ot
      JOIN routes orr ON orr.tenant_id = ot.tenant_id AND orr.id = ot.route_id
      WHERE ot.tenant_id = nb.tenant_id AND ot.vehicle_id = @read_vehicle_id::bigint
        AND orr.direction <> r.direction
        AND ot.status IN ('started', 'completed')
        AND ot.started_at <= @read_at::timestamptz
        AND (ot.ended_at IS NULL OR ot.ended_at >= @read_at::timestamptz)
  )
RETURNING nb.trip_id, nb.student_id;

-- name: LockNotOnBusAlert :one
-- Ingest → M8R.14 clearance: locks the trip's not_on_bus alert to update its details/student_id/resolution.
SELECT id, status, details FROM alerts
WHERE tenant_id = @tenant_id::bigint AND source_key = 'not_on_bus:' || @trip_id::bigint AND kind = 'not_on_bus'
FOR UPDATE;

-- name: UpdateNotOnBusAlert :exec
-- Ingest → M8R.14 clearance: updates details and student_id, and resolves the alert when @resolve is true.
UPDATE alerts
SET details = @details::jsonb,
    student_id = sqlc.narg(student_id)::bigint,
    status = CASE WHEN @resolve::boolean AND status <> 'resolved' THEN 'resolved' ELSE status END,
    resolved_at = CASE WHEN @resolve::boolean AND status <> 'resolved' THEN GREATEST(at, @at::timestamptz) ELSE resolved_at END,
    resolution = CASE WHEN @resolve::boolean AND status <> 'resolved' THEN @resolution::text ELSE resolution END
WHERE tenant_id = @tenant_id::bigint AND id = @id::bigint AND kind = 'not_on_bus';
