-- Alerts from the apps and the portal (docs/05 §4, §7). Every query runs under RLS (the session's school); the scope
-- parameter is the campus-scoped user's own campus (null = all campuses), matched on the alert's campus — the trip's
-- route campus, else the bus's; an alert with neither is seen only by all-campus users.

-- name: CrewSOSTrip :one
-- Driver app → SOS (M4.5; human decision 2026-12-16): the caller's trip as driver or attendant, today's (IST) or one
-- still running. A given id must be one, whatever its status (no row → 404); none given → the running one first,
-- then a scheduled, a completed, a cancelled one, each the nearest planned start to now (no row → no trip or bus).
SELECT t.id, t.vehicle_id
FROM trips t
JOIN routes r ON r.tenant_id = t.tenant_id AND r.id = t.route_id
WHERE (t.service_date = (now() AT TIME ZONE 'Asia/Kolkata')::date OR t.status = 'started')
  AND (sqlc.narg(trip_id)::bigint IS NULL OR t.id = sqlc.narg(trip_id)::bigint)
  AND EXISTS (SELECT 1 FROM crew c
              WHERE c.tenant_id = t.tenant_id AND c.user_id = @user_id::bigint
                AND c.id IN (t.driver_crew_id, t.attendant_crew_id))
ORDER BY CASE t.status WHEN 'started' THEN 0 WHEN 'scheduled' THEN 1 WHEN 'completed' THEN 2 ELSE 3 END,
         abs(extract(epoch FROM ((t.service_date + r.planned_start) AT TIME ZONE 'Asia/Kolkata') - now())), t.id
LIMIT 1;

-- name: RaiseCrewSOS :one
-- Driver app → SOS: the critical sos alert, once per Idempotency-Key (source_key "app-sos:<user id>:<key>"; a retry
-- → no row; CrewSOSByKey reads it either way). Position: the app's, else the bus's last fix (details.position says which; pos_at for
-- the bus's), else none.
INSERT INTO alerts (tenant_id, kind, severity, vehicle_id, trip_id, at, lat, lon, details, source, source_key)
SELECT app_tenant(), 'sos', 'critical', sqlc.narg(vehicle_id)::bigint, sqlc.narg(trip_id)::bigint, now(),
       CASE WHEN sqlc.narg(lat)::double precision IS NOT NULL THEN sqlc.narg(lat)::double precision ELSE vl.lat END,
       CASE WHEN sqlc.narg(lat)::double precision IS NOT NULL THEN sqlc.narg(lon)::double precision ELSE vl.lon END,
       jsonb_build_object('src', 'app', 'by_user', @user_id::bigint,
                          'position', CASE WHEN sqlc.narg(lat)::double precision IS NOT NULL THEN 'app'
                                           WHEN vl.lat IS NOT NULL THEN 'bus' ELSE 'none' END)
         || CASE WHEN sqlc.narg(lat)::double precision IS NULL AND vl.at IS NOT NULL
                 THEN jsonb_build_object('pos_at', vl.at) ELSE '{}'::jsonb END,
       'driver_app', @source_key::text
FROM (SELECT 1) one
LEFT JOIN vehicle_live vl ON vl.vehicle_id = sqlc.narg(vehicle_id)::bigint
ON CONFLICT (tenant_id, source_key) DO NOTHING
RETURNING id;

-- name: CrewSOSByKey :one
-- Driver app → SOS: the alert of this Idempotency-Key (just raised, or raised by the first call of a retry).
SELECT id, at, trip_id, status FROM alerts WHERE source_key = @source_key::text AND kind = 'sos';

-- name: QueueCrewSOSPush :execrows
-- Driver app → SOS, same transaction: the first round of staff pushes, as ingest's QueueSOSPush (platform) under RLS —
-- pushed_at/pushes on the alert, one urgent 'sos' push per active owner/admin/transport manager who sees its campus;
-- the worker repeats them every minute until acknowledged (M4.5).
WITH due AS (
    UPDATE alerts a
    SET details = a.details || jsonb_build_object('pushed_at', now(), 'pushes', 1)
    WHERE a.id = @alert_id::bigint AND a.kind = 'sos' AND a.status = 'open' AND NOT (a.details ? 'pushes')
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

-- name: OpenSOS :many
-- Portal → siren (every screen, polled every 10 s for `live` users): the open (unacknowledged) SOS alerts of the
-- caller's scope, newest first, at most 20.
SELECT a.id, a.at, a.lat, a.lon, a.source, a.trip_id, a.details, v.label AS bus, r.code AS route,
       u.name AS raised_by
FROM alerts a
LEFT JOIN vehicles v ON v.tenant_id = a.tenant_id AND v.id = a.vehicle_id
LEFT JOIN trips t    ON t.tenant_id = a.tenant_id AND t.id = a.trip_id
LEFT JOIN routes r   ON r.tenant_id = t.tenant_id AND r.id = t.route_id
LEFT JOIN users u    ON u.tenant_id = a.tenant_id AND u.id = (a.details->>'by_user')::bigint
WHERE a.kind = 'sos' AND a.status = 'open'
  AND (sqlc.narg(scope)::bigint IS NULL OR coalesce(r.campus_id, v.campus_id) = sqlc.narg(scope)::bigint)
ORDER BY a.at DESC, a.id DESC
LIMIT 20;

-- name: AcknowledgeAlert :one
-- Portal → acknowledge (siren, alerts inbox): an open alert of the caller's scope becomes acknowledged (an SOS stops
-- repeating); already acknowledged or resolved → unchanged (changed = false). No row → out of scope (404).
WITH target AS (
    SELECT a.id, a.kind, a.status, a.acknowledged_at
    FROM alerts a
    LEFT JOIN vehicles v ON v.tenant_id = a.tenant_id AND v.id = a.vehicle_id
    LEFT JOIN trips t    ON t.tenant_id = a.tenant_id AND t.id = a.trip_id
    LEFT JOIN routes r   ON r.tenant_id = t.tenant_id AND r.id = t.route_id
    WHERE a.id = @id::bigint
      AND (sqlc.narg(scope)::bigint IS NULL OR coalesce(r.campus_id, v.campus_id) = sqlc.narg(scope)::bigint)
    FOR UPDATE OF a
), upd AS (
    UPDATE alerts a SET status = 'acknowledged', acknowledged_by = @user_id::bigint, acknowledged_at = now()
    FROM target
    WHERE a.id = target.id AND target.status = 'open'
    RETURNING a.id, a.status, a.acknowledged_at
)
SELECT target.id, target.kind, coalesce(upd.status, target.status)::text AS status,
       coalesce(upd.acknowledged_at, target.acknowledged_at) AS acknowledged_at, (upd.id IS NOT NULL)::boolean AS changed
FROM target LEFT JOIN upd ON upd.id = target.id;

-- name: ListAlerts :many
-- Portal → Alerts inbox (M6.1): alerts of the caller's scope, newest first, paged by id (before; limit+1). status:
-- 'active' = open + acknowledged, else one status; kind optional. can_clear_unit: a unit SOS not yet cleared at the
-- unit whose bus has an installed unit. urgent_first (the portal bell, M8R.28a): high/critical before normal, then
-- newest first — one page only, the handler refuses before with it.
SELECT a.id, a.kind, a.severity, a.status, a.at, a.source, a.vehicle_id, v.label AS bus_label, a.trip_id,
       r.id AS route_id, r.code AS route_code, a.student_id, s.name AS student_name,
       coalesce((
           SELECT jsonb_agg(jsonb_build_object('id', st.id, 'label', st.name) ORDER BY st.name, st.id)
           FROM students st
           WHERE st.tenant_id = a.tenant_id
             AND jsonb_typeof(a.details->'student_ids') = 'array'
             AND st.id IN (SELECT (v)::bigint FROM jsonb_array_elements_text(a.details->'student_ids') AS v WHERE v ~ '^[0-9]+$')
       ), '[]'::jsonb)::jsonb AS students,
       a.lat, a.lon, a.details,
       a.acknowledged_at, ua.name AS acknowledged_by, a.resolved_at, ur.name AS resolved_by, a.resolution,
       (a.kind = 'sos' AND a.source = 'unit' AND a.status <> 'resolved' AND NOT (a.details ? 'cleared_at')
        AND EXISTS (SELECT 1 FROM bus_units bu
                    WHERE bu.tenant_id = a.tenant_id AND bu.vehicle_id = a.vehicle_id AND bu.status = 'installed')
       )::boolean AS can_clear_unit
FROM alerts a
LEFT JOIN vehicles v ON v.tenant_id = a.tenant_id AND v.id = a.vehicle_id
LEFT JOIN trips t    ON t.tenant_id = a.tenant_id AND t.id = a.trip_id
LEFT JOIN routes r   ON r.tenant_id = t.tenant_id AND r.id = t.route_id
LEFT JOIN students s ON s.tenant_id = a.tenant_id AND s.id = a.student_id
LEFT JOIN users ua   ON ua.tenant_id = a.tenant_id AND ua.id = a.acknowledged_by
LEFT JOIN users ur   ON ur.tenant_id = a.tenant_id AND ur.id = a.resolved_by
WHERE CASE @status::text WHEN 'active' THEN a.status IN ('open', 'acknowledged') WHEN 'any' THEN true
                         ELSE a.status = @status::text END
  AND (sqlc.narg(kind)::text IS NULL OR a.kind = sqlc.narg(kind)::text)
  AND (sqlc.narg(before)::bigint IS NULL OR a.id < sqlc.narg(before)::bigint)
  AND (sqlc.narg(scope)::bigint IS NULL OR coalesce(r.campus_id, v.campus_id) = sqlc.narg(scope)::bigint)
ORDER BY (@urgent_first::boolean AND a.severity IN ('high', 'critical')) DESC, a.id DESC
LIMIT @lim::int;

-- name: AlertInScope :one
-- Portal → resolve / clear at the unit: the alert of the caller's scope, locked (no row → 404), with whether its bus
-- has an installed unit.
SELECT a.id, a.kind, a.source, a.status, a.details,
       EXISTS (SELECT 1 FROM bus_units bu
               WHERE bu.tenant_id = a.tenant_id AND bu.vehicle_id = a.vehicle_id AND bu.status = 'installed'
       )::boolean AS has_unit
FROM alerts a
LEFT JOIN vehicles v ON v.tenant_id = a.tenant_id AND v.id = a.vehicle_id
LEFT JOIN trips t    ON t.tenant_id = a.tenant_id AND t.id = a.trip_id
LEFT JOIN routes r   ON r.tenant_id = t.tenant_id AND r.id = t.route_id
WHERE a.id = @id::bigint
  AND (sqlc.narg(scope)::bigint IS NULL OR coalesce(r.campus_id, v.campus_id) = sqlc.narg(scope)::bigint)
FOR UPDATE OF a;

-- name: ResolveAlert :execrows
-- Portal → resolve (M6.1): an open or acknowledged alert → resolved with the resolution; an open one is stamped
-- acknowledged by the same user. Called after AlertInScope; 0 rows → already resolved (409).
UPDATE alerts
SET status = 'resolved', resolved_by = @user_id::bigint, resolved_at = now(), resolution = @resolution::text,
    acknowledged_by = coalesce(acknowledged_by, @user_id::bigint), acknowledged_at = coalesce(acknowledged_at, now())
WHERE id = @id::bigint AND status IN ('open', 'acknowledged');

-- name: RequestSOSClear :one
-- Portal → clear at the unit (M6.1): stamps clear_requested_at/by on a unit SOS (ingest queues SOS_CLEAR for the
-- bus's unit and sets clear_cmd_id). A request still waiting for ingest is kept as is (changed = false). Called
-- after AlertInScope and its checks.
WITH upd AS (
    UPDATE alerts a
    SET details = (a.details - 'clear_cmd_id')
                  || jsonb_build_object('clear_requested_at', now(), 'clear_requested_by', @user_id::bigint)
    WHERE a.id = @id::bigint AND (NOT (a.details ? 'clear_requested_at') OR a.details ? 'clear_cmd_id')
    RETURNING a.id, (a.details->>'clear_requested_at')::timestamptz AS at
)
SELECT a.id, coalesce(upd.at, (a.details->>'clear_requested_at')::timestamptz)::timestamptz AS clear_requested_at,
       (upd.id IS NOT NULL)::boolean AS changed
FROM alerts a LEFT JOIN upd ON upd.id = a.id
WHERE a.id = @id::bigint;
