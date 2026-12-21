-- name: Dashboard :one
-- Portal → Dashboard (M6.1): the counts of the caller's scope (null = all campuses), one round trip. Alerts and
-- incidents by the trip's route campus, else the bus's; trips by route campus; buses and students by their campus.
SELECT al.open_n AS alerts_open, al.critical_n AS alerts_critical, al.high_n AS alerts_high,
       tr.scheduled_n AS trips_scheduled, tr.started_n AS trips_started, tr.completed_n AS trips_completed,
       tr.cancelled_n AS trips_cancelled, bu.active_n AS buses_active, bu.online_n AS buses_online,
       inc.n AS incidents_open, rq.n AS requests_open, ab.n AS absences_today
FROM
  (SELECT count(*)::int AS open_n,
          (count(*) FILTER (WHERE a.severity = 'critical'))::int AS critical_n,
          (count(*) FILTER (WHERE a.severity = 'high'))::int AS high_n
   FROM alerts a
   LEFT JOIN vehicles v ON v.tenant_id = a.tenant_id AND v.id = a.vehicle_id
   LEFT JOIN trips t    ON t.tenant_id = a.tenant_id AND t.id = a.trip_id
   LEFT JOIN routes r   ON r.tenant_id = t.tenant_id AND r.id = t.route_id
   WHERE a.status IN ('open', 'acknowledged')
     AND (sqlc.narg(scope)::bigint IS NULL OR coalesce(r.campus_id, v.campus_id) = sqlc.narg(scope)::bigint)) al,
  (SELECT (count(*) FILTER (WHERE t.status = 'scheduled'))::int AS scheduled_n,
          (count(*) FILTER (WHERE t.status = 'started'))::int AS started_n,
          (count(*) FILTER (WHERE t.status = 'completed'))::int AS completed_n,
          (count(*) FILTER (WHERE t.status = 'cancelled'))::int AS cancelled_n
   FROM trips t
   JOIN routes r ON r.tenant_id = t.tenant_id AND r.id = t.route_id
   WHERE t.service_date = (now() AT TIME ZONE 'Asia/Kolkata')::date
     AND (sqlc.narg(scope)::bigint IS NULL OR r.campus_id = sqlc.narg(scope)::bigint)) tr,
  (SELECT count(*)::int AS active_n, (count(*) FILTER (WHERE u.id IS NOT NULL))::int AS online_n -- M8R.12
   FROM vehicles v
   LEFT JOIN bus_units u ON u.tenant_id = v.tenant_id AND u.vehicle_id = v.id AND u.status = 'installed'
                        AND u.last_status->>'online' = 'true'
   WHERE v.status <> 'retired'
     AND (sqlc.narg(scope)::bigint IS NULL OR v.campus_id = sqlc.narg(scope)::bigint)) bu,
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
   WHERE x.cancelled_at IS NULL AND x.on_date = (now() AT TIME ZONE 'Asia/Kolkata')::date
     AND (sqlc.narg(scope)::bigint IS NULL OR s.campus_id = sqlc.narg(scope)::bigint)) ab;
