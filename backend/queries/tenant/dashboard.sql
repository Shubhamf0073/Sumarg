-- name: Dashboard :one
-- Portal → Dashboard (M6.1, M8R.34): summary rollup CTE in the caller's scope (null = all campuses), one round trip.
-- campus_found lets a school-wide caller verify ?campus_id= in the same query (no row leak across RLS → 404).
-- Alerts and incidents by the trip's route campus, else the bus's; trips by route campus; buses and students by
-- their campus; crew licences by the crew user's campus.
WITH ctx AS (
    SELECT (now() AT TIME ZONE 'Asia/Kolkata')::date AS today_ist
),
today_trips AS (
    SELECT t.tenant_id, t.id, t.route_id, t.status, r.direction
    FROM trips t
    JOIN routes r ON r.tenant_id = t.tenant_id AND r.id = t.route_id
    CROSS JOIN ctx
    WHERE t.service_date = ctx.today_ist
      AND (sqlc.narg(scope)::bigint IS NULL OR r.campus_id = sqlc.narg(scope)::bigint)
),
active_trips AS (
    SELECT tenant_id, id, route_id, direction FROM today_trips WHERE status <> 'cancelled'
)
SELECT (sqlc.narg(scope)::bigint IS NULL
        OR EXISTS (SELECT 1 FROM campuses c WHERE c.id = sqlc.narg(scope)::bigint))::boolean AS campus_found,
       al.open_n AS alerts_open, al.critical_n AS alerts_critical, al.high_n AS alerts_high,
       al.left_on_bus_n AS left_on_bus_open,
       tr.scheduled_n AS trips_scheduled, tr.started_n AS trips_started, tr.completed_n AS trips_completed,
       tr.cancelled_n AS trips_cancelled,
       bu.active_n AS buses_active, bu.online_n AS buses_online,
       bu.antenna_warn_n AS units_antenna_warn, bu.docs_expiring_n AS vehicle_docs_expiring_30d,
       cr.expiring_n AS crew_licences_expiring_30d,
       inc.n AS incidents_open, rq.n AS requests_open, ab.n AS absences_today,
       rd.expected_n AS expected_today, rd.boarded_n AS boarded_today, rd.alighted_n AS alighted_today,
       rd.absent_n AS absent_today, rd.not_on_bus_n AS not_on_bus_today,
       sw.empty_clear_n AS empty_scans_clear
FROM
  (SELECT count(*)::int AS open_n,
          (count(*) FILTER (WHERE a.severity = 'critical'))::int AS critical_n,
          (count(*) FILTER (WHERE a.severity = 'high'))::int AS high_n,
          (count(*) FILTER (WHERE a.kind = 'left_on_bus'))::int AS left_on_bus_n
   FROM alerts a
   LEFT JOIN vehicles v ON v.tenant_id = a.tenant_id AND v.id = a.vehicle_id
   LEFT JOIN trips t    ON t.tenant_id = a.tenant_id AND t.id = a.trip_id
   LEFT JOIN routes r   ON r.tenant_id = t.tenant_id AND r.id = t.route_id
   WHERE a.status IN ('open', 'acknowledged')
     AND (sqlc.narg(scope)::bigint IS NULL OR coalesce(r.campus_id, v.campus_id) = sqlc.narg(scope)::bigint)) al,
  (SELECT (count(*) FILTER (WHERE status = 'scheduled'))::int AS scheduled_n,
          (count(*) FILTER (WHERE status = 'started'))::int AS started_n,
          (count(*) FILTER (WHERE status = 'completed'))::int AS completed_n,
          (count(*) FILTER (WHERE status = 'cancelled'))::int AS cancelled_n
   FROM today_trips) tr,
  (SELECT count(*)::int AS active_n,
          (count(*) FILTER (WHERE u.id IS NOT NULL AND u.last_status->>'online' = 'true'))::int AS online_n,
          (count(*) FILTER (WHERE u.id IS NOT NULL
                             AND (u.last_status->'rdr'->>'ok' = 'false'
                                  OR strpos(coalesce(u.last_status->'rdr'->>'ant', ''), '0') > 0)))::int AS antenna_warn_n,
          (count(*) FILTER (WHERE v.status = 'active'
                             AND (v.fitness_expiry <= ctx.today_ist + 30
                                  OR v.insurance_expiry <= ctx.today_ist + 30
                                  OR v.permit_expiry <= ctx.today_ist + 30
                                  OR v.puc_expiry <= ctx.today_ist + 30)))::int AS docs_expiring_n
   FROM vehicles v
   CROSS JOIN ctx
   LEFT JOIN bus_units u ON u.tenant_id = v.tenant_id AND u.vehicle_id = v.id AND u.status = 'installed'
   WHERE v.status <> 'retired'
     AND (sqlc.narg(scope)::bigint IS NULL OR v.campus_id = sqlc.narg(scope)::bigint)) bu,
  (SELECT count(*)::int AS expiring_n
   FROM crew c
   JOIN users u ON u.tenant_id = c.tenant_id AND u.id = c.user_id
   CROSS JOIN ctx
   WHERE c.status = 'active'
     AND c.licence_expiry IS NOT NULL
     AND c.licence_expiry <= ctx.today_ist + 30
     AND (sqlc.narg(scope)::bigint IS NULL OR u.campus_id = sqlc.narg(scope)::bigint)) cr,
  (SELECT count(*)::int AS n
   FROM incidents i
   LEFT JOIN vehicles v ON v.tenant_id = i.tenant_id AND v.id = i.vehicle_id
   LEFT JOIN trips t    ON t.tenant_id = i.tenant_id AND t.id = i.trip_id
   LEFT JOIN routes r   ON r.tenant_id = t.tenant_id AND r.id = t.route_id
   WHERE i.status IN ('open', 'in_progress')
     AND (sqlc.narg(scope)::bigint IS NULL OR coalesce(r.campus_id, v.campus_id) = sqlc.narg(scope)::bigint)) inc,
  (SELECT count(*)::int AS n
   FROM requests q JOIN students s ON s.tenant_id = q.tenant_id AND s.id = q.student_id
   WHERE q.status = 'open'
     AND (sqlc.narg(scope)::bigint IS NULL OR s.campus_id = sqlc.narg(scope)::bigint)) rq,
  (SELECT count(*)::int AS n
   FROM absences x JOIN students s ON s.tenant_id = x.tenant_id AND s.id = x.student_id
   CROSS JOIN ctx
   WHERE x.cancelled_at IS NULL AND x.on_date = ctx.today_ist
     AND (sqlc.narg(scope)::bigint IS NULL OR s.campus_id = sqlc.narg(scope)::bigint)) ab,
  (SELECT st_rd.expected_n,
          bd_rd.boarded_n,
          bd_rd.alighted_n,
          st_rd.absent_n,
          (SELECT count(*)::int
           FROM trip_not_boarded tnb
           JOIN active_trips atp ON atp.tenant_id = tnb.tenant_id AND atp.id = tnb.trip_id
           WHERE tnb.cleared_at IS NULL) AS not_on_bus_n
   FROM
     (SELECT count(DISTINCT st.id)::int AS expected_n,
             (count(*) FILTER (WHERE EXISTS (
                 SELECT 1 FROM absences x
                 CROSS JOIN ctx
                 WHERE x.tenant_id = st.tenant_id AND x.student_id = st.id
                   AND x.cancelled_at IS NULL AND x.on_date = ctx.today_ist
                   AND x.direction IN (atp.direction, 'both')
             )))::int AS absent_n
      FROM active_trips atp
      JOIN students st ON st.tenant_id = atp.tenant_id AND st.status = 'active' AND st.transport
        AND ((atp.direction = 'to_school' AND st.to_route_id = atp.route_id)
             OR (atp.direction = 'from_school' AND st.from_route_id = atp.route_id))) st_rd,
     (SELECT (count(DISTINCT (b.trip_id, b.student_id)) FILTER (WHERE b.kind = 'board'))::int AS boarded_n,
             (count(DISTINCT (b.trip_id, b.student_id)) FILTER (WHERE b.kind = 'alight'))::int AS alighted_n
      FROM boardings b
      JOIN active_trips atp ON atp.tenant_id = b.tenant_id AND atp.id = b.trip_id
      WHERE b.voided_at IS NULL) bd_rd) rd,
  (SELECT count(DISTINCT e.trip_id)::int AS empty_clear_n
   FROM unit_events e
   JOIN active_trips atp ON atp.tenant_id = e.tenant_id AND atp.id = e.trip_id
   CROSS JOIN ctx
   WHERE e.kind = 'SCAN'
     AND e.d->>'why' = 'empty'
     AND e.scan_cards = '{}'::text[]
     AND coalesce(e.d->>'n', '0') = '0'
     AND e.at >= (ctx.today_ist::timestamp AT TIME ZONE 'Asia/Kolkata')
     AND e.at < ((ctx.today_ist + 1)::timestamp AT TIME ZONE 'Asia/Kolkata')) sw;

-- name: DashboardActiveTrips :many
-- Portal → Dashboard (M8R.34, A44): today's (IST) operational trips in scope (max 120), started → scheduled → completed
-- → cancelled, then planned_start ASC. Includes uncleared not_on_bus count (distinct from absent_count), active stop
-- progress, next pending stop, and vehicle_live.eta_next_at (null until AIS-140 / M8R.2 populates it).
WITH ctx AS (
    SELECT (now() AT TIME ZONE 'Asia/Kolkata')::date AS today_ist
),
day_trips AS (
    SELECT t.tenant_id, t.id AS trip_id, t.route_id, r.code AS route_code, r.name AS route_name,
           r.direction, t.status, r.planned_start, t.started_at, t.ended_at, t.started_by,
           t.vehicle_id, v.label AS bus_label, v.reg_no AS bus_reg_no,
           u.uid AS unit_uid,
           coalesce(u.last_status->>'online' = 'true', false)::boolean AS unit_online
    FROM trips t
    JOIN routes r ON r.tenant_id = t.tenant_id AND r.id = t.route_id
    JOIN vehicles v ON v.tenant_id = t.tenant_id AND v.id = t.vehicle_id
    LEFT JOIN bus_units u ON u.tenant_id = t.tenant_id AND u.vehicle_id = t.vehicle_id AND u.status = 'installed'
    CROSS JOIN ctx
    WHERE t.service_date = ctx.today_ist
      AND (sqlc.narg(scope)::bigint IS NULL OR r.campus_id = sqlc.narg(scope)::bigint)
    ORDER BY CASE t.status WHEN 'started' THEN 0 WHEN 'scheduled' THEN 1 WHEN 'completed' THEN 2 ELSE 3 END,
             r.planned_start ASC, t.id ASC
    LIMIT 120
),
roster AS (
    SELECT dt.trip_id,
           count(*)::int AS expected_riders,
           (count(*) FILTER (WHERE EXISTS (
               SELECT 1 FROM absences x
               WHERE x.tenant_id = st.tenant_id AND x.student_id = st.id
                 AND x.cancelled_at IS NULL
                 AND x.on_date = (SELECT today_ist FROM ctx)
                 AND x.direction IN (dt.direction, 'both')
           )))::int AS absent_count
    FROM day_trips dt
    JOIN students st ON st.tenant_id = dt.tenant_id AND st.status = 'active' AND st.transport
      AND ((dt.direction = 'to_school' AND st.to_route_id = dt.route_id)
           OR (dt.direction = 'from_school' AND st.from_route_id = dt.route_id))
    GROUP BY dt.trip_id
),
bstats AS (
    SELECT dt.trip_id,
           (count(DISTINCT b.student_id) FILTER (WHERE b.kind = 'board'))::int AS boarded_count,
           (count(DISTINCT b.student_id) FILTER (WHERE b.kind = 'alight'))::int AS alighted_count,
           max(b.at)::timestamptz AS last_boarding_at
    FROM day_trips dt
    JOIN boardings b ON b.tenant_id = dt.tenant_id AND b.trip_id = dt.trip_id AND b.voided_at IS NULL
    GROUP BY dt.trip_id
),
nbstats AS (
    SELECT dt.trip_id,
           count(*)::int AS not_on_bus_count
    FROM day_trips dt
    JOIN trip_not_boarded tnb
      ON tnb.tenant_id = dt.tenant_id
     AND tnb.trip_id = dt.trip_id
     AND tnb.cleared_at IS NULL
    WHERE tnb.tenant_id = app_tenant()
    GROUP BY dt.trip_id
),
sstats AS (
    SELECT s.route_id,
           count(*)::int AS stops_total
    FROM stops s
    WHERE s.tenant_id = app_tenant()
      AND s.is_active
      AND s.route_id IN (SELECT route_id FROM day_trips)
    GROUP BY s.route_id
),
tsstats AS (
    SELECT dt.trip_id,
           count(*)::int AS stops_done
    FROM day_trips dt
    JOIN trip_stops ts
      ON ts.tenant_id = dt.tenant_id
     AND ts.trip_id = dt.trip_id
     AND ts.arrived_at IS NOT NULL
    JOIN stops s
      ON s.tenant_id = ts.tenant_id
     AND s.id = ts.stop_id
     AND s.route_id = dt.route_id
     AND s.is_active
    WHERE ts.tenant_id = app_tenant()
    GROUP BY dt.trip_id
),
next_stop AS (
    SELECT DISTINCT ON (dt.trip_id)
           dt.trip_id,
           s.seq::int AS next_stop_seq,
           s.name::text AS next_stop_name
    FROM day_trips dt
    JOIN stops s
      ON s.tenant_id = dt.tenant_id
     AND s.route_id = dt.route_id
     AND s.is_active
    LEFT JOIN trip_stops ts
      ON ts.tenant_id = dt.tenant_id
     AND ts.trip_id = dt.trip_id
     AND ts.stop_id = s.id
    WHERE s.tenant_id = app_tenant()
      AND ts.arrived_at IS NULL
      AND NOT coalesce(ts.skipped, false)
    ORDER BY dt.trip_id, s.seq ASC
),
estats AS (
    SELECT dt.trip_id,
           bool_or(e.kind = 'SCAN' AND e.d->>'why' = 'empty' AND coalesce(e.scan_cards = '{}'::text[], false)
                   AND coalesce(e.d->>'n', '0') = '0')::boolean AS empty_sweep_clear,
           max(e.at)::timestamptz AS last_unit_event_at
    FROM day_trips dt
    CROSS JOIN ctx
    JOIN unit_events e ON e.tenant_id = dt.tenant_id AND e.vehicle_id = dt.vehicle_id AND e.trip_id = dt.trip_id
      AND e.at >= least(coalesce(dt.started_at, ctx.today_ist::timestamp AT TIME ZONE 'Asia/Kolkata'),
                        ctx.today_ist::timestamp AT TIME ZONE 'Asia/Kolkata')
      AND e.at < ((ctx.today_ist + 1)::timestamp AT TIME ZONE 'Asia/Kolkata')
    GROUP BY dt.trip_id
)
SELECT dt.trip_id, dt.route_id, dt.route_code, dt.route_name, dt.direction, dt.status, dt.planned_start,
       dt.started_at, dt.ended_at, dt.started_by, dt.vehicle_id, dt.bus_label, dt.bus_reg_no,
       dt.unit_uid, dt.unit_online,
       coalesce(ro.expected_riders, 0)::int AS expected_riders,
       coalesce(bs.boarded_count, 0)::int AS boarded_count,
       coalesce(bs.alighted_count, 0)::int AS alighted_count,
       coalesce(ro.absent_count, 0)::int AS absent_count,
       coalesce(nb.not_on_bus_count, 0)::int AS not_on_bus_count,
       coalesce(es.empty_sweep_clear, false)::boolean AS empty_sweep_clear,
       coalesce(ss.stops_total, 0)::int AS stops_total,
       coalesce(ts.stops_done, 0)::int AS stops_done,
       ns.next_stop_seq,
       ns.next_stop_name,
       vl.eta_next_at,
       bs.last_boarding_at,
       es.last_unit_event_at
FROM day_trips dt
LEFT JOIN roster ro ON ro.trip_id = dt.trip_id
LEFT JOIN bstats bs ON bs.trip_id = dt.trip_id
LEFT JOIN nbstats nb ON nb.trip_id = dt.trip_id
LEFT JOIN sstats ss ON ss.route_id = dt.route_id
LEFT JOIN tsstats ts ON ts.trip_id = dt.trip_id
LEFT JOIN next_stop ns ON ns.trip_id = dt.trip_id
LEFT JOIN vehicle_live vl
  ON vl.tenant_id = dt.tenant_id
 AND vl.vehicle_id = dt.vehicle_id
 AND vl.trip_id = dt.trip_id
 AND dt.status = 'started'
 AND ns.next_stop_seq IS NOT NULL
LEFT JOIN estats es ON es.trip_id = dt.trip_id
ORDER BY CASE dt.status WHEN 'started' THEN 0 WHEN 'scheduled' THEN 1 WHEN 'completed' THEN 2 ELSE 3 END,
         dt.planned_start ASC, dt.trip_id ASC;

-- name: DashboardActivityBuckets :many
-- Portal → Dashboard (M8R.34): today's non-voided boardings in scope grouped into 30-minute Asia/Kolkata slots.
WITH ctx AS (
    SELECT (now() AT TIME ZONE 'Asia/Kolkata')::date AS today_ist
)
SELECT to_char(
           date_trunc('hour', b.at AT TIME ZONE 'Asia/Kolkata')
           + CASE WHEN extract(minute FROM b.at AT TIME ZONE 'Asia/Kolkata') >= 30
                  THEN interval '30 minutes' ELSE interval '0 minutes' END,
           'HH24:MI'
       )::text AS bucket_ist,
       (count(*) FILTER (WHERE b.kind = 'board'))::int AS boards,
       (count(*) FILTER (WHERE b.kind = 'alight'))::int AS alights
FROM trips t
JOIN routes r ON r.tenant_id = t.tenant_id AND r.id = t.route_id
JOIN boardings b ON b.tenant_id = t.tenant_id AND b.trip_id = t.id AND b.voided_at IS NULL
CROSS JOIN ctx
WHERE t.service_date = ctx.today_ist
  AND (sqlc.narg(scope)::bigint IS NULL OR r.campus_id = sqlc.narg(scope)::bigint)
  AND b.at >= (ctx.today_ist::timestamp AT TIME ZONE 'Asia/Kolkata')
  AND b.at < ((ctx.today_ist + 1)::timestamp AT TIME ZONE 'Asia/Kolkata')
GROUP BY 1
ORDER BY 1 ASC;

-- name: DashboardOpenAlerts :many
-- Portal → Dashboard (M8R.34): top 10 open/acknowledged alerts in scope ordered critical → high → normal, newest first.
SELECT a.id, a.kind, a.severity, a.status, a.at, a.details,
       v.label AS vehicle_label, r.code AS route_code, a.trip_id
FROM alerts a
LEFT JOIN vehicles v ON v.tenant_id = a.tenant_id AND v.id = a.vehicle_id
LEFT JOIN trips t    ON t.tenant_id = a.tenant_id AND t.id = a.trip_id
LEFT JOIN routes r   ON r.tenant_id = t.tenant_id AND r.id = t.route_id
WHERE a.status <> 'resolved'
  AND (sqlc.narg(scope)::bigint IS NULL OR coalesce(r.campus_id, v.campus_id) = sqlc.narg(scope)::bigint)
ORDER BY CASE a.severity WHEN 'critical' THEN 0 WHEN 'high' THEN 1 ELSE 2 END,
         a.at DESC, a.id DESC
LIMIT 10;
