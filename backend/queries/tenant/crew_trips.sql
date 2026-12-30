-- Driver app: a trip's inspection, start and end (docs/04 "Apps", docs/05 §1); school portal: the inspection
-- override. RLS limits every query to the session's school; the driver is matched on crew.user_id = the session's
-- user. "Today" is the IST date. Every start/end sends NOTIFY sf_trips in the same transaction: ingest then queues
-- TRIP_START/TRIP_END for the bus's unit and re-checks its no_trip taps (M4.2).

-- name: DriverTrip :one
-- Inspection / start / end: the trip, locked, only if the caller is its driver (no row → 404).
SELECT t.id, t.status, t.vehicle_id, t.started_by, t.ended_by, t.inspection_ok,
       (t.inspection_override_at IS NOT NULL)::boolean AS overridden,
       (t.service_date = (now() AT TIME ZONE 'Asia/Kolkata')::date)::boolean AS is_today
FROM trips t
WHERE t.id = @id::bigint
  AND EXISTS (SELECT 1 FROM crew c
              WHERE c.tenant_id = t.tenant_id AND c.id = t.driver_crew_id AND c.user_id = @user_id::bigint)
FOR UPDATE OF t;

-- name: LockBusTrips :exec
-- Start (app and unit): serialises the trips of one bus, so two starts can't both see it free. Key space 2 = trips
-- per bus, key = vehicle id mod 2^31−1 (Go: locks.BusTrips); the unit path (queries/platform) takes the same lock.
SELECT pg_advisory_xact_lock(2, @lock_key::int);

-- name: RunningTripOnBus :one
-- Start: another trip already running on the bus (no row = free). A start ends it only when the driver confirmed.
-- Its route's campus: a campus-scoped portal user may not end another campus's trip (M8R.16a).
SELECT t.id, r.code AS route_code, t.started_at, r.campus_id
FROM trips t
JOIN routes r ON r.tenant_id = t.tenant_id AND r.id = t.route_id
WHERE t.vehicle_id = @vehicle_id::bigint AND t.status = 'started' AND t.id <> @id::bigint;

-- name: AutoEndTrip :one
-- Start, after the driver confirmed: the bus's previous trip ends now (ended_by auto).
UPDATE trips SET status = 'completed', ended_at = now(), ended_by = 'auto', version = version + 1
WHERE id = @id::bigint AND status = 'started'
RETURNING id;

-- name: StartTripByDriver :one
-- Start: the trip runs from now (started_by driver_app).
UPDATE trips SET status = 'started', started_at = now(), started_by = 'driver_app', version = version + 1
WHERE id = @id::bigint AND status = 'scheduled'
RETURNING id;

-- name: EndTripByDriver :one
-- End: the running trip is completed now (ended_by driver_app).
UPDATE trips SET status = 'completed', ended_at = now(), ended_by = 'driver_app', version = version + 1
WHERE id = @id::bigint AND status = 'started'
RETURNING id;

-- name: CrewTripState :one
-- Inspection / start / end: what the driver app shows after the change.
SELECT t.id, t.status, t.started_at, t.started_by, t.ended_at, t.ended_by, t.inspection_ok,
       (t.inspection_override_at IS NOT NULL)::boolean AS overridden
FROM trips t
WHERE t.id = @id::bigint;

-- name: NotifyTrips :exec
-- Start / end, same tx: wakes ingest (queue the unit's command, re-check no_trip taps). Delivered on commit only.
SELECT pg_notify('sf_trips', '');

-- name: QueueTripStarted :execrows
-- Start, same tx (M4.4b, docs/05 §6): a to-school trip that just started → one 'trip_started' push per linked
-- guardian of the route's riders (active transport students on it in its direction, not marked absent for it that
-- day), once per trip (dedupe). A from-school trip's is queued when the child boards (ingest). English text; the
-- sender renders the guardian's language from data. No child's name goes in it.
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
WHERE t.id = @trip_id::bigint AND t.status = 'started'
  AND coalesce(ts.notify_trip_started, true)
  AND NOT EXISTS (SELECT 1 FROM absences ab
                  WHERE ab.tenant_id = s.tenant_id AND ab.student_id = s.id AND ab.on_date = t.service_date
                    AND ab.direction IN ('to_school', 'both') AND ab.cancelled_at IS NULL)
ON CONFLICT (tenant_id, dedupe_key) DO NOTHING;

-- name: QueueArrivedSchool :execrows
-- End (app, or auto when the driver starts another trip), same tx (M4.4b, docs/05 §6): a to-school trip that ended
-- with the bus inside its campus's geofence → one 'arrived_school' push per linked guardian of the children who
-- boarded it (a board not voided), once per trip (dedupe). The bus is where its last fix in the 10 min before the
-- end puts it; no fix → no push. The time shown is the trip's end. No child's name goes in it.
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
JOIN LATERAL (SELECT p.lat, p.lon FROM positions p
              WHERE p.tenant_id = t.tenant_id AND p.vehicle_id = t.vehicle_id
                AND p.at BETWEEN t.ended_at - interval '10 minutes' AND t.ended_at
              ORDER BY p.at DESC LIMIT 1) e ON true
JOIN boardings b ON b.tenant_id = t.tenant_id AND b.trip_id = t.id AND b.kind = 'board' AND b.voided_at IS NULL
JOIN student_guardians sg ON sg.tenant_id = b.tenant_id AND sg.student_id = b.student_id AND sg.is_active
WHERE t.id = @trip_id::bigint AND t.status = 'completed'
  AND coalesce(ts.notify_arrived_school, true)
  AND 2 * 6371000 * asin(sqrt(power(sin(radians(c.lat - e.lat) / 2), 2)
        + cos(radians(e.lat)) * cos(radians(c.lat)) * power(sin(radians(c.lon - e.lon) / 2), 2))) <= c.geofence_m
ON CONFLICT (tenant_id, dedupe_key) DO NOTHING;

-- name: SaveInspection :exec
-- Inspection: the driver's latest checklist for the trip (one row per trip; a re-check replaces it).
INSERT INTO inspections (tenant_id, trip_id, crew_id, items, passed, notes, at)
SELECT t.tenant_id, t.id, t.driver_crew_id, @items::jsonb, @passed::boolean, @notes::text, now()
FROM trips t
WHERE t.id = @trip_id::bigint AND t.driver_crew_id IS NOT NULL
ON CONFLICT (tenant_id, trip_id) DO UPDATE
SET crew_id = EXCLUDED.crew_id, items = EXCLUDED.items, passed = EXCLUDED.passed, notes = EXCLUDED.notes,
    at = EXCLUDED.at;

-- name: SetTripInspection :exec
-- Inspection: the trip's gate follows the latest checklist, and any new checklist ends the school's override (it
-- allowed the failure it saw; a new failure needs a new decision — the audit log keeps the old one).
UPDATE trips SET inspection_ok = @passed::boolean, inspection_override_by = NULL, inspection_override_at = NULL,
                 inspection_override_reason = NULL, version = version + 1
WHERE id = @id::bigint AND status = 'scheduled';

-- name: RaiseInspectionAlert :one
-- Inspection failed: the trip's inspection_failed alert (source_key "inspection:<trip id>"), for the staff. Still
-- open → only its failed checks follow the latest; resolved (a passing re-check or an override) → open again.
-- fresh = raised or reopened now (its at is the transaction's time): the staff are pushed again (M4.3b).
INSERT INTO alerts (tenant_id, kind, severity, vehicle_id, trip_id, at, details, source, source_key)
SELECT t.tenant_id, 'inspection_failed', 'high', t.vehicle_id, t.id, now(), @details::jsonb, 'driver_app',
       'inspection:' || t.id
FROM trips t
WHERE t.id = @trip_id::bigint
ON CONFLICT (tenant_id, source_key) DO UPDATE
SET details = EXCLUDED.details,
    at = CASE WHEN alerts.status = 'resolved' THEN EXCLUDED.at ELSE alerts.at END,
    status = CASE WHEN alerts.status = 'resolved' THEN 'open' ELSE alerts.status END,
    acknowledged_by = CASE WHEN alerts.status = 'resolved' THEN NULL ELSE alerts.acknowledged_by END,
    acknowledged_at = CASE WHEN alerts.status = 'resolved' THEN NULL ELSE alerts.acknowledged_at END,
    resolved_by = NULL, resolved_at = NULL, resolution = NULL
RETURNING id, (at = now())::boolean AS fresh;

-- name: QueueInspectionStaffPush :execrows
-- Inspection failed, same tx, when the alert was raised or reopened: one 'alert' push per active owner/admin/
-- transport manager who sees the bus's campus (the trip's route campus, else the bus's) — as ingest's
-- QueueAlertStaffPush, under RLS. The dedupe key carries the alert's at (µs), so a reopen pushes again (human decision
-- 2026-12-16); M4.4 sends them.
INSERT INTO notifications (tenant_id, user_id, event, channel, title, body, data, dedupe_key)
SELECT a.tenant_id, u.id, 'alert', 'push', 'Inspection failed',
       v.label || CASE WHEN r.code IS NOT NULL THEN ' (' || r.code || ')' ELSE '' END || ' at '
         || to_char(a.at AT TIME ZONE 'Asia/Kolkata', 'HH24:MI'),
       jsonb_build_object('screen', 'alert', 'alert_id', a.id, 'kind', a.kind, 'severity', a.severity,
                          'bus', v.label, 'route', r.code, 'trip_id', a.trip_id),
       'alert:' || a.id || ':' || u.id || ':' || (extract(epoch FROM a.at) * 1000000)::bigint
FROM alerts a
JOIN vehicles v ON v.tenant_id = a.tenant_id AND v.id = a.vehicle_id
LEFT JOIN trips t  ON t.tenant_id = a.tenant_id AND t.id = a.trip_id
LEFT JOIN routes r ON r.tenant_id = t.tenant_id AND r.id = t.route_id
JOIN users u ON u.tenant_id = a.tenant_id AND u.is_active AND u.role IN ('owner', 'admin', 'transport_manager')
            AND (u.campus_id IS NULL OR u.campus_id = coalesce(r.campus_id, v.campus_id))
WHERE a.id = @alert_id::bigint AND a.kind = 'inspection_failed' AND a.severity IN ('critical', 'high')
ON CONFLICT (tenant_id, dedupe_key) DO NOTHING;

-- name: ResolveInspectionAlert :execrows
-- A passing re-check or the staff override: the trip's inspection_failed alert is resolved.
UPDATE alerts SET status = 'resolved', resolved_by = @user_id::bigint, resolved_at = now(),
                  resolution = @resolution::text
WHERE source_key = 'inspection:' || @trip_id::bigint AND kind = 'inspection_failed' AND status <> 'resolved';

-- name: OverrideInspection :one
-- Portal override (transport): a scheduled trip whose latest inspection failed may start. Conditional on the version
-- the page was loaded with; scope is checked by GetTrip first. No row → a re-read tells which 409.
UPDATE trips SET inspection_override_by = @user_id::bigint, inspection_override_at = now(),
                 inspection_override_reason = @reason::text, version = version + 1
WHERE id = @id::bigint AND version = @version::int AND status = 'scheduled' AND inspection_ok = false
  AND inspection_override_at IS NULL
RETURNING id;
