-- Alerts raised by ingest from fixes and unit events (M4.3a, docs/05 §4). Platform pool: every query names the tenant.

-- name: SpeedLimit :one
-- Ingest → overspeed: the school's speed limit (default 40 km/h without a settings row).
SELECT coalesce((SELECT ts.speed_limit_kmph FROM tenant_settings ts WHERE ts.tenant_id = @tenant_id::bigint),
                40)::integer AS speed_limit_kmph;

-- name: TripRouteShape :one
-- Ingest → route deviation, once per running trip (and after a restart): the trip's start and its route's stored road
-- path (null until computed: no deviation check — human decision 2026-12-08). No row = not this bus's started trip.
SELECT t.started_at, r.polyline
FROM trips t
JOIN routes r ON r.tenant_id = t.tenant_id AND r.id = t.route_id
WHERE t.tenant_id = @tenant_id::bigint AND t.id = @trip_id::bigint AND t.vehicle_id = @vehicle_id::bigint
  AND t.status = 'started' AND t.started_at IS NOT NULL;

-- name: OpenEpisodeAlert :one
-- Ingest → overspeed/deviation after a restart: the bus's latest episode of this kind (on this trip, for a deviation)
-- that has not ended, raised since @since — so the episode goes on instead of raising a second alert.
SELECT source_key, at, details FROM alerts
WHERE tenant_id = @tenant_id::bigint AND vehicle_id = @vehicle_id::bigint AND kind = @kind::text
  AND source = 'system' AND details->>'ended_at' IS NULL AND at >= @since::timestamptz
  AND (sqlc.narg(trip_id)::bigint IS NULL OR trip_id = sqlc.narg(trip_id)::bigint)
ORDER BY at DESC, id DESC
LIMIT 1;

-- name: InsertEpisodeAlert :one
-- Ingest → an overspeed or route deviation episode confirmed from a bus's fixes, in the positions' transaction: one
-- per episode (source_key "<kind>:<bus>:<start unix>"); a resent batch adds nothing.
INSERT INTO alerts (tenant_id, kind, severity, vehicle_id, trip_id, at, lat, lon, details, source, source_key)
VALUES (@tenant_id::bigint, @kind::text, @severity::text, @vehicle_id::bigint, sqlc.narg(trip_id)::bigint,
        @at::timestamptz, @lat::double precision, @lon::double precision, @details::jsonb, 'system',
        @source_key::text)
ON CONFLICT (tenant_id, source_key) DO NOTHING
RETURNING id;

-- name: PatchEpisodeAlert :execrows
-- Ingest → an episode goes on (max, last_at) or ends (ended_at): its alert's details follow; the alert stays open
-- for staff (human decision 2026-12-08). An ended episode is never patched again.
UPDATE alerts SET details = details || @patch::jsonb
WHERE tenant_id = @tenant_id::bigint AND source_key = @source_key::text AND vehicle_id = @vehicle_id::bigint
  AND source = 'system' AND details->>'ended_at' IS NULL;

-- name: QueueAlertStaffPush :execrows
-- Ingest → a critical/high alert, same transaction: one 'alert' push per active owner/admin/transport manager of
-- the school who sees the bus's campus (the trip's route campus, else the bus's), once per alert and user. The
-- worker sends it (M4.4). A normal alert queues nothing.
INSERT INTO notifications (tenant_id, user_id, event, channel, title, body, data, dedupe_key)
SELECT a.tenant_id, u.id, 'alert', 'push',
       CASE a.kind WHEN 'route_deviation' THEN 'Bus off route' WHEN 'power_cut' THEN 'Bus unit lost power'
                   WHEN 'tamper' THEN 'Bus unit tampered' WHEN 'sos' THEN 'SOS' ELSE 'Bus alert' END,
       v.label || CASE WHEN r.code IS NOT NULL THEN ' (' || r.code || ')' ELSE '' END || ' at '
         || to_char(a.at AT TIME ZONE 'Asia/Kolkata', 'HH24:MI'),
       jsonb_build_object('screen', 'alert', 'alert_id', a.id, 'kind', a.kind, 'severity', a.severity,
                          'bus', v.label, 'route', r.code, 'trip_id', a.trip_id),
       'alert:' || a.id || ':' || u.id
FROM alerts a
JOIN vehicles v ON v.tenant_id = a.tenant_id AND v.id = a.vehicle_id
LEFT JOIN trips t  ON t.tenant_id = a.tenant_id AND t.id = a.trip_id
LEFT JOIN routes r ON r.tenant_id = t.tenant_id AND r.id = t.route_id
JOIN users u ON u.tenant_id = a.tenant_id AND u.is_active AND u.role IN ('owner', 'admin', 'transport_manager')
            AND (u.campus_id IS NULL OR u.campus_id = coalesce(r.campus_id, v.campus_id))
WHERE a.tenant_id = @tenant_id::bigint AND a.id = @alert_id::bigint AND a.severity IN ('critical', 'high')
ON CONFLICT (tenant_id, dedupe_key) DO NOTHING;

-- name: TripWindowAt :one
-- Ingest → POWER_CUT: the bus's trip whose window holds `at` — from 30 min before the route's planned start (or the
-- start, if earlier) to the trip's end; a trip not started yet only on its own IST day (human decision 2026-12-08).
-- None → the event is stored only.
SELECT t.id
FROM trips t
JOIN routes r ON r.tenant_id = t.tenant_id AND r.id = t.route_id
WHERE t.tenant_id = @tenant_id::bigint AND t.vehicle_id = @vehicle_id::bigint
  AND t.service_date BETWEEN @day_before::date AND @day::date
  AND (t.status IN ('started', 'completed') OR (t.status = 'scheduled' AND t.service_date = @day::date))
  AND @at::timestamptz >= least(((t.service_date + r.planned_start) AT TIME ZONE 'Asia/Kolkata')
                                  - interval '30 minutes', coalesce(t.started_at, 'infinity'::timestamptz))
  AND (t.ended_at IS NULL OR @at::timestamptz <= t.ended_at)
ORDER BY CASE t.status WHEN 'started' THEN 0 WHEN 'completed' THEN 1 ELSE 2 END, t.started_at DESC NULLS LAST,
         t.id DESC
LIMIT 1;

-- name: PowerRestored :execrows
-- Ingest → POWER_RESTORE: the bus's power_cut alerts of the last day with no restore yet get restored_at (@patch = {"restored_at": …}, @since = a day before); they stay
-- open for staff (human decision 2026-12-08).
UPDATE alerts SET details = details || @patch::jsonb
WHERE tenant_id = @tenant_id::bigint AND vehicle_id = @vehicle_id::bigint AND kind = 'power_cut'
  AND details->>'restored_at' IS NULL AND at BETWEEN @since::timestamptz AND @restored_at::timestamptz;
