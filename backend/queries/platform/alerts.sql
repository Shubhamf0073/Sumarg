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
                   WHEN 'tamper' THEN 'Bus unit tampered' WHEN 'sos' THEN 'SOS'
                   WHEN 'late_start' THEN 'Bus not started' WHEN 'not_dropped' THEN 'Child not dropped'
                   WHEN 'unit_offline' THEN 'Bus unit offline' WHEN 'left_on_bus' THEN 'Child or card left on bus'
                   WHEN 'not_on_bus' THEN 'Not on the bus'
                   ELSE 'Bus alert' END,
       CASE WHEN a.kind = 'not_on_bus' THEN
           v.label || CASE WHEN r.code IS NOT NULL THEN ' (' || r.code || ')' ELSE '' END || ': '
             || CASE coalesce(jsonb_array_length(a.details->'student_ids'), 0)
                WHEN 1 THEN '1 student not found on any bus'
                ELSE coalesce(jsonb_array_length(a.details->'student_ids'), 0)::text || ' students not found on any bus'
                END
       ELSE
           v.label || CASE WHEN r.code IS NOT NULL THEN ' (' || r.code || ')' ELSE '' END || ' at '
             || to_char(a.at AT TIME ZONE 'Asia/Kolkata', 'HH24:MI')
       END,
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

-- ═══ M4.3b: alerts from time and trip end (docs/05 §1, §3, §4; human decisions 2026-12-16) ═══

-- name: RaiseLateStarts :many
-- Worker → every minute: a scheduled trip of @day still not started 10 min after its route's planned start gets one
-- late_start alert (high: staff are pushed — human decision 2026-12-16), at that moment. A trip added after that
-- moment (by hand, for a time already past) isn't late. One statement for every school; each row is its trip's own
-- tenant. trips_scheduled_day narrows the scan.
INSERT INTO alerts (tenant_id, kind, severity, vehicle_id, trip_id, at, details, source, source_key)
SELECT t.tenant_id, 'late_start', 'high', t.vehicle_id, t.id, p.planned + interval '10 minutes',
       jsonb_build_object('planned_start', p.planned), 'system', 'late_start:' || t.id
FROM trips t
JOIN routes r ON r.tenant_id = t.tenant_id AND r.id = t.route_id
CROSS JOIN LATERAL (SELECT (t.service_date + r.planned_start) AT TIME ZONE 'Asia/Kolkata' AS planned) p
WHERE t.service_date = @day::date AND t.status = 'scheduled'
  AND p.planned + interval '10 minutes' <= @now::timestamptz
  AND t.created_at <= p.planned + interval '10 minutes'
  AND NOT EXISTS (SELECT 1 FROM alerts x WHERE x.tenant_id = t.tenant_id AND x.source_key = 'late_start:' || t.id)
ORDER BY t.tenant_id, t.id
ON CONFLICT (tenant_id, source_key) DO NOTHING
RETURNING tenant_id, id;

-- name: LateStartsStarted :execrows
-- Worker → every minute: a late_start alert (since @since) whose trip has started records started_at; it stays open
-- for staff (human decision 2026-12-08).
UPDATE alerts a SET details = a.details || jsonb_build_object('started_at', t.started_at)
FROM trips t
WHERE a.kind = 'late_start' AND a.source = 'system' AND a.at >= @since::timestamptz
  AND NOT (a.details ? 'started_at')
  AND t.tenant_id = a.tenant_id AND t.id = a.trip_id AND t.started_at IS NOT NULL;

-- name: RaiseUnitOffline :many
-- Worker → every minute: the unit installed on a trip's bus has sent nothing for 10 min within the trip's window —
-- from the route's planned start (or the start, if earlier) to the trip's end (human decision 2026-12-16). A trip not
-- started yet (only on @day) counts until 2 h after its planned start, or until another trip of the bus starts
-- (human decision 2026-12-16, after review: late_start already covers the trip itself). One unit_offline alert
-- per trip and silence — high on a started trip (staff pushed: delay isn't judged while the unit is silent; human
-- decision 2026-12-16), normal on one not started yet (late_start is the high one there): at = its start (the later of the last message and the window's start),
-- source_key "unit_offline:<trip>:<start unix>". One statement for every school: the scheduled arm uses
-- trips_scheduled_day, the started one the small trips_one_running (one row per running bus).
INSERT INTO alerts (tenant_id, kind, severity, vehicle_id, trip_id, at, details, source, source_key)
SELECT t.tenant_id, 'unit_offline', CASE WHEN t.status = 'started' THEN 'high' ELSE 'normal' END, t.vehicle_id,
       t.id, w.silent_from,
       jsonb_build_object('unit_id', u.id, 'last_seen_at', u.last_seen_at), 'system',
       'unit_offline:' || t.id || ':' || extract(epoch FROM w.silent_from)::bigint
FROM trips t
JOIN routes r    ON r.tenant_id = t.tenant_id AND r.id = t.route_id
JOIN bus_units u ON u.tenant_id = t.tenant_id AND u.vehicle_id = t.vehicle_id AND u.status = 'installed'
CROSS JOIN LATERAL (SELECT (t.service_date + r.planned_start) AT TIME ZONE 'Asia/Kolkata' AS planned) p
CROSS JOIN LATERAL (
    SELECT GREATEST(u.last_seen_at, LEAST(p.planned, coalesce(t.started_at, 'infinity'::timestamptz))) AS silent_from,
           CASE WHEN t.status = 'started' THEN 'infinity'::timestamptz
                ELSE LEAST(p.planned + interval '2 hours',
                           coalesce((SELECT min(o.started_at) FROM trips o
                                     WHERE o.tenant_id = t.tenant_id AND o.vehicle_id = t.vehicle_id
                                       AND o.id <> t.id AND o.started_at >= p.planned),
                                    'infinity'::timestamptz)) END AS window_end) w
WHERE ((t.status = 'started' AND t.service_date BETWEEN @day_before::date AND @day::date)
       OR (t.status = 'scheduled' AND t.service_date = @day::date))
  AND w.silent_from + interval '10 minutes' <= @now::timestamptz
  AND w.silent_from + interval '10 minutes' <= w.window_end
  AND NOT EXISTS (SELECT 1 FROM alerts x WHERE x.tenant_id = t.tenant_id
                    AND x.source_key = 'unit_offline:' || t.id || ':' || extract(epoch FROM w.silent_from)::bigint)
ORDER BY t.tenant_id, t.id
ON CONFLICT (tenant_id, source_key) DO NOTHING
RETURNING tenant_id, id;

-- name: UnitsBackOnline :execrows
-- Worker → every minute: a unit_offline alert (since @since) whose unit has been heard from since records back_at;
-- it stays open for staff. A later silence is a new alert.
UPDATE alerts a SET details = a.details || jsonb_build_object('back_at', u.last_seen_at)
FROM bus_units u
WHERE a.kind = 'unit_offline' AND a.source = 'system' AND a.at >= @since::timestamptz
  AND NOT (a.details ? 'back_at')
  AND u.tenant_id = a.tenant_id AND u.id = (a.details->>'unit_id')::bigint AND u.last_seen_at > a.at;

-- name: DelayTripStops :many
-- Worker → every minute (delay): every running trip whose bus's live position is on that trip and fresh (since
-- @fresh_since — a unit replaying its backlog isn't judged), with its active stops in route order: offset (learned,
-- else planned — the plan is the planned start + this offset, human decision 2026-12-16) and what trip_stops
-- recorded, for internal/shared/eta. One statement for every school; trips_one_running narrows the scan. The
-- "approaching" push (docs/05 §5, M4.4) reads the same rows: the bus's live position, each stop's place and the
-- school's approach_minutes / notify_approach and notify_delay.
SELECT t.tenant_id, t.id AS trip_id, t.vehicle_id, t.started_at::timestamptz AS started_at,
       ((t.service_date + r.planned_start) AT TIME ZONE 'Asia/Kolkata')::timestamptz AS planned_start,
       coalesce(s.delay_alert_minutes, 10)::integer AS delay_alert_minutes,
       coalesce(s.notify_delay, true)::boolean AS notify_delay,
       coalesce(s.approach_minutes, 5)::integer AS approach_minutes,
       coalesce(s.notify_approach, true)::boolean AS notify_approach,
       l.lat AS bus_lat, l.lon AS bus_lon,
       st.id AS stop_id, st.name AS stop_name, COALESCE(st.learned_offset_s, st.planned_offset_s)::integer AS offset_s,
       st.lat AS stop_lat, st.lon AS stop_lon,
       x.arrived_at, x.departed_at, COALESCE(x.skipped, false)::boolean AS skipped
FROM trips t
JOIN routes r        ON r.tenant_id = t.tenant_id AND r.id = t.route_id
JOIN vehicle_live l  ON l.tenant_id = t.tenant_id AND l.vehicle_id = t.vehicle_id AND l.trip_id = t.id
                    AND l.at >= @fresh_since::timestamptz
JOIN stops st        ON st.tenant_id = t.tenant_id AND st.route_id = t.route_id AND st.is_active
LEFT JOIN tenant_settings s ON s.tenant_id = t.tenant_id
LEFT JOIN trip_stops x ON x.tenant_id = t.tenant_id AND x.trip_id = t.id AND x.stop_id = st.id
WHERE t.status = 'started' AND t.started_at IS NOT NULL
ORDER BY t.tenant_id, t.id, st.seq;

-- name: UpsertDelayAlert :execrows
-- Worker → a running trip's next stop is late by ≥ the school's delay_alert_minutes: the trip's one delay alert
-- (normal; source_key "delay:<trip>"), whose details follow the latest late stop: rewritten only when that stop
-- changes or its lateness moves by 5 min or more (an overdue ETA follows now, so late_min grows every minute).
INSERT INTO alerts (tenant_id, kind, severity, vehicle_id, trip_id, at, details, source, source_key)
VALUES (@tenant_id::bigint, 'delay', 'normal', @vehicle_id::bigint, @trip_id::bigint, @at::timestamptz,
        @details::jsonb, 'system', 'delay:' || @trip_id::bigint)
ON CONFLICT (tenant_id, source_key) DO UPDATE SET details = EXCLUDED.details
WHERE alerts.details->>'stop_id' IS DISTINCT FROM EXCLUDED.details->>'stop_id'
   OR abs(coalesce((alerts.details->>'late_min')::integer, 0) - (EXCLUDED.details->>'late_min')::integer) >= 5;

-- name: QueueDelayPush :execrows
-- Worker → with the delay alert: one 'delay' push per trip, stop and guardian (dedupe) for each late stop in @stops
-- ([{stop_id, late_min, eta}]) — to the linked guardians of the active transport students who get on/off there on
-- this route in its direction, not marked absent for it that day, if the school has notify_delay on. English text;
-- the sender (M4.4) renders the guardian's language from data. No other child's name goes in it.
INSERT INTO notifications (tenant_id, guardian_id, event, channel, title, body, data, dedupe_key)
SELECT DISTINCT t.tenant_id, sg.guardian_id, 'delay', 'push', 'Bus running late',
       v.label || ' is running ~' || x.late_min || ' min late',
       jsonb_build_object('screen', 'tracking', 'trip_id', t.id, 'stop_id', x.stop_id, 'late_min', x.late_min,
                          'eta', x.eta, 'bus', v.label, 'route', r.code),
       'delay:' || t.id || ':' || x.stop_id || ':' || sg.guardian_id
FROM trips t
JOIN routes r   ON r.tenant_id = t.tenant_id AND r.id = t.route_id
JOIN vehicles v ON v.tenant_id = t.tenant_id AND v.id = t.vehicle_id
LEFT JOIN tenant_settings ts ON ts.tenant_id = t.tenant_id
CROSS JOIN jsonb_to_recordset(@stops::jsonb) AS x(stop_id bigint, late_min integer, eta timestamptz)
JOIN students s ON s.tenant_id = t.tenant_id AND s.status = 'active' AND s.transport
               AND CASE r.direction WHEN 'to_school' THEN s.to_route_id ELSE s.from_route_id END = r.id
               AND CASE r.direction WHEN 'to_school' THEN s.to_stop_id ELSE s.from_stop_id END = x.stop_id
JOIN student_guardians sg ON sg.tenant_id = s.tenant_id AND sg.student_id = s.id AND sg.is_active
WHERE t.tenant_id = @tenant_id::bigint AND t.id = @trip_id::bigint
  AND coalesce(ts.notify_delay, true)
  AND NOT EXISTS (SELECT 1 FROM absences ab
                  WHERE ab.tenant_id = s.tenant_id AND ab.student_id = s.id AND ab.on_date = t.service_date
                    AND ab.direction IN (r.direction, 'both') AND ab.cancelled_at IS NULL)
ON CONFLICT (tenant_id, dedupe_key) DO NOTHING;

-- name: QueueApproachPush :execrows
-- Worker → every minute: the "approaching" push (docs/05 §5–§6) for each stop ahead in @stops ([{stop_id, min, eta}])
-- that the bus is within the school's approach_minutes or 1.5 km of — to the linked guardians of the active
-- transport students who get on/off there on this route in its direction, not marked absent for it that day, if
-- the school has notify_approach on. Once per trip, stop and guardian (dedupe): a student has one stop per
-- direction, so that is at most once per trip per student, and a guardian with two children at one stop gets one.
-- English text; the sender renders the guardian's language from data. No child's name goes in it.
INSERT INTO notifications (tenant_id, guardian_id, event, channel, title, body, data, dedupe_key)
SELECT DISTINCT t.tenant_id, sg.guardian_id, 'approaching', 'push', 'Bus nearby',
       v.label || ' is about ' || x.min || ' min from ' || st.name,
       jsonb_build_object('screen', 'tracking', 'trip_id', t.id, 'stop_id', x.stop_id, 'min', x.min,
                          'eta', x.eta, 'bus', v.label, 'stop', st.name),
       'approaching:' || t.id || ':' || x.stop_id || ':' || sg.guardian_id
FROM trips t
JOIN routes r   ON r.tenant_id = t.tenant_id AND r.id = t.route_id
JOIN vehicles v ON v.tenant_id = t.tenant_id AND v.id = t.vehicle_id
LEFT JOIN tenant_settings ts ON ts.tenant_id = t.tenant_id
CROSS JOIN jsonb_to_recordset(@stops::jsonb) AS x(stop_id bigint, min integer, eta timestamptz)
JOIN stops st   ON st.tenant_id = t.tenant_id AND st.id = x.stop_id AND st.route_id = t.route_id
JOIN students s ON s.tenant_id = t.tenant_id AND s.status = 'active' AND s.transport
               AND CASE r.direction WHEN 'to_school' THEN s.to_route_id ELSE s.from_route_id END = r.id
               AND CASE r.direction WHEN 'to_school' THEN s.to_stop_id ELSE s.from_stop_id END = x.stop_id
JOIN student_guardians sg ON sg.tenant_id = s.tenant_id AND sg.student_id = s.id AND sg.is_active
WHERE t.tenant_id = @tenant_id::bigint AND t.id = @trip_id::bigint AND t.status = 'started'
  AND coalesce(ts.notify_approach, true)
  AND NOT EXISTS (SELECT 1 FROM absences ab
                  WHERE ab.tenant_id = s.tenant_id AND ab.student_id = s.id AND ab.on_date = t.service_date
                    AND ab.direction IN (r.direction, 'both') AND ab.cancelled_at IS NULL)
ON CONFLICT (tenant_id, dedupe_key) DO NOTHING;

-- name: RaiseNotDropped :many
-- Ingest → trip follow-up: a from-school trip completed since @since whose student's latest boarding (not voided)
-- is a board gets one not_dropped alert per student (high; source_key "not_dropped:<trip>:<student>") at the trip's
-- end; the staff push goes with it, parents are not told (docs/05 §3). trips_ended narrows the scan.
INSERT INTO alerts (tenant_id, kind, severity, vehicle_id, trip_id, student_id, at, details, source, source_key)
SELECT t.tenant_id, 'not_dropped', 'high', t.vehicle_id, t.id, b.student_id, t.ended_at,
       jsonb_build_object('boarded_at', b.at, 'stop_id', b.stop_id), 'system',
       'not_dropped:' || t.id || ':' || b.student_id
FROM trips t
JOIN routes r ON r.tenant_id = t.tenant_id AND r.id = t.route_id AND r.direction = 'from_school'
JOIN LATERAL (SELECT DISTINCT ON (x.student_id) x.student_id, x.kind, x.at, x.stop_id
              FROM boardings x
              WHERE x.tenant_id = t.tenant_id AND x.trip_id = t.id AND x.voided_at IS NULL
              ORDER BY x.student_id, x.at DESC, x.id DESC) b ON b.kind = 'board'
WHERE t.ended_at > @since::timestamptz AND t.status = 'completed'
  AND NOT EXISTS (SELECT 1 FROM alerts x WHERE x.tenant_id = t.tenant_id
                    AND x.source_key = 'not_dropped:' || t.id || ':' || b.student_id)
ORDER BY t.tenant_id, t.id, b.student_id
ON CONFLICT (tenant_id, source_key) DO NOTHING
RETURNING tenant_id, id;

-- ═══ M4.5: SOS pushes until acknowledged (docs/05 §7; human decisions 2026-12-16) ═══

-- name: QueueSOSPush :execrows
-- Ingest → a unit's new SOS, same transaction: the first round of staff pushes. The alert records pushed_at/pushes
-- (the worker's repeats count from them); one 'sos' push (urgent, Android channel "sos") per active owner/admin/
-- transport manager who sees the campus (the trip's route campus, else the bus's; none → all-campus users only).
-- Dedupe "sos:<alert id>:<user id>:<round>". Only an open SOS that has never been pushed.
WITH due AS (
    UPDATE alerts a
    SET details = a.details || jsonb_build_object('pushed_at', @now::timestamptz, 'pushes', 1)
    WHERE a.tenant_id = @tenant_id::bigint AND a.id = @alert_id::bigint AND a.kind = 'sos' AND a.status = 'open'
      AND NOT (a.details ? 'pushes')
    RETURNING a.tenant_id, a.id, a.vehicle_id, a.trip_id, a.at, a.source, a.severity, 1 AS round
)
INSERT INTO notifications (tenant_id, user_id, event, channel, title, body, data, dedupe_key)
SELECT d.tenant_id, u.id, 'sos', 'push', 'SOS',
       coalesce(v.label, 'No bus') || CASE WHEN r.code IS NOT NULL THEN ' (' || r.code || ')' ELSE '' END
         || ' at ' || to_char(d.at AT TIME ZONE 'Asia/Kolkata', 'HH24:MI')
         || CASE d.source WHEN 'driver_app' THEN ' · from the driver app' ELSE '' END,
       jsonb_build_object('screen', 'alert', 'alert_id', d.id, 'kind', 'sos', 'severity', d.severity,
                          'bus', v.label, 'route', r.code, 'trip_id', d.trip_id, 'round', d.round),
       'sos:' || d.id || ':' || u.id || ':' || d.round
FROM due d
LEFT JOIN vehicles v ON v.tenant_id = d.tenant_id AND v.id = d.vehicle_id
LEFT JOIN trips t    ON t.tenant_id = d.tenant_id AND t.id = d.trip_id
LEFT JOIN routes r   ON r.tenant_id = t.tenant_id AND r.id = t.route_id
JOIN users u ON u.tenant_id = d.tenant_id AND u.is_active AND u.role IN ('owner', 'admin', 'transport_manager')
            AND (u.campus_id IS NULL OR u.campus_id = coalesce(r.campus_id, v.campus_id))
ON CONFLICT (tenant_id, dedupe_key) DO NOTHING;

-- name: QueueSOSRepeats :execrows
-- Worker → every minute: every SOS still open (not acknowledged, not resolved) whose last round was at or before @due_before (now − 55 s) pushes
-- the same staff again — no cap (human decision 2026-12-16); a unit's SOS_CLEAR doesn't stop it, only a human's ack
-- does. One statement for every school; each row is its alert's own tenant. An SOS never pushed (its raise failed to
-- queue) starts here at round 1.
WITH due AS (
    UPDATE alerts a
    SET details = a.details || jsonb_build_object('pushed_at', @now::timestamptz,
                                                  'pushes', coalesce((a.details->>'pushes')::int, 0) + 1)
    WHERE a.kind = 'sos' AND a.status = 'open'
      AND coalesce((a.details->>'pushed_at')::timestamptz, '-infinity') <= @due_before::timestamptz
    RETURNING a.tenant_id, a.id, a.vehicle_id, a.trip_id, a.at, a.source, a.severity,
              (a.details->>'pushes')::int AS round
)
INSERT INTO notifications (tenant_id, user_id, event, channel, title, body, data, dedupe_key)
SELECT d.tenant_id, u.id, 'sos', 'push', CASE WHEN d.round > 1 THEN 'SOS — not acknowledged' ELSE 'SOS' END,
       coalesce(v.label, 'No bus') || CASE WHEN r.code IS NOT NULL THEN ' (' || r.code || ')' ELSE '' END
         || ' at ' || to_char(d.at AT TIME ZONE 'Asia/Kolkata', 'HH24:MI')
         || CASE d.source WHEN 'driver_app' THEN ' · from the driver app' ELSE '' END,
       jsonb_build_object('screen', 'alert', 'alert_id', d.id, 'kind', 'sos', 'severity', d.severity,
                          'bus', v.label, 'route', r.code, 'trip_id', d.trip_id, 'round', d.round),
       'sos:' || d.id || ':' || u.id || ':' || d.round
FROM due d
LEFT JOIN vehicles v ON v.tenant_id = d.tenant_id AND v.id = d.vehicle_id
LEFT JOIN trips t    ON t.tenant_id = d.tenant_id AND t.id = d.trip_id
LEFT JOIN routes r   ON r.tenant_id = t.tenant_id AND r.id = t.route_id
JOIN users u ON u.tenant_id = d.tenant_id AND u.is_active AND u.role IN ('owner', 'admin', 'transport_manager')
            AND (u.campus_id IS NULL OR u.campus_id = coalesce(r.campus_id, v.campus_id))
ON CONFLICT (tenant_id, dedupe_key) DO NOTHING;

-- name: SOSCleared :execrows
-- Ingest → SOS_CLEAR (key switch at the unit, or the unit's ack of the command): the bus's unit SOS alerts of the last
-- day without one get cleared_at/cleared_by (@patch). They stay open and keep pushing until a human acknowledges
-- (human decision 2026-12-16).
UPDATE alerts SET details = details || @patch::jsonb
WHERE tenant_id = @tenant_id::bigint AND vehicle_id = @vehicle_id::bigint AND kind = 'sos' AND source = 'unit'
  AND details->>'cleared_at' IS NULL AND at BETWEEN @since::timestamptz AND @cleared_at::timestamptz;

-- name: SOSClearsDue :many
-- Ingest → trip follow-up (M6.1): unit SOS alerts a portal user asked to clear at the unit (clear_requested_at
-- since @since) that ingest hasn't queued yet and the unit hasn't cleared, with the bus's installed unit — the
-- unit's own tenant and bus (invariant 1). Every school; oldest first.
SELECT a.tenant_id, a.id, u.id AS unit_id, (a.details->>'clear_requested_at')::timestamptz AS requested_at
FROM alerts a
JOIN bus_units u ON u.tenant_id = a.tenant_id AND u.vehicle_id = a.vehicle_id AND u.status = 'installed'
WHERE a.kind = 'sos' AND a.source = 'unit' AND a.status <> 'resolved'
  AND a.details ? 'clear_requested_at' AND NOT (a.details ? 'clear_cmd_id') AND NOT (a.details ? 'cleared_at')
  AND (a.details->>'clear_requested_at')::timestamptz > @since::timestamptz
ORDER BY (a.details->>'clear_requested_at')::timestamptz, a.id
LIMIT 200
FOR UPDATE OF a SKIP LOCKED;

-- name: MarkSOSClearQueued :execrows
-- Ingest → trip follow-up: the SOS_CLEAR command queued for the alert (once: a second round finds clear_cmd_id).
UPDATE alerts SET details = details || jsonb_build_object('clear_cmd_id', @cmd_id::bigint)
WHERE tenant_id = @tenant_id::bigint AND id = @id::bigint AND NOT (details ? 'clear_cmd_id');
