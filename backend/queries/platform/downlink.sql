-- Ingest downlink (M3.5): the retained config.v1 of every allocated/installed unit (school settings, its bus's routes
-- and stops, roster, running trip) and the unit_commands queue. Platform pool (BYPASSRLS): every query joins tenant
-- tables on the unit's own tenant_id from bus_units (invariant 1), never on anything a unit sent.

-- name: ConfigUnits :many
-- Ingest → config publisher: units that may connect (allocated/installed in a school), with what their config needs.
-- A school without a tenant_settings row (not created through the admin) gets the column defaults, never no config.
SELECT u.id, u.uid, u.tenant_id::bigint AS tenant_id, u.vehicle_id, u.status, u.cfg_ver, u.cfg_hash,
       t.code AS tenant_code, COALESCE(s.speed_limit_kmph, 40)::smallint AS speed_limit_kmph,
       COALESCE(s.photo_on_tap, false)::boolean AS photo_on_tap,  -- no settings row: no photos (M8R.11)
       COALESCE(vr.ver, 0)::bigint AS roster_ver
FROM bus_units u
JOIN tenants t ON t.id = u.tenant_id
LEFT JOIN tenant_settings s ON s.tenant_id = u.tenant_id
LEFT JOIN vehicle_rosters vr ON vr.tenant_id = u.tenant_id AND vr.vehicle_id = u.vehicle_id
WHERE u.status IN ('allocated', 'installed') AND u.tenant_id IS NOT NULL
ORDER BY u.id;

-- name: ConfigRoutes :many
-- Ingest → config publisher: the active routes of each installed unit's bus, in its school.
SELECT u.id AS unit_id, r.id, r.code, r.direction, r.planned_start
FROM bus_units u
JOIN routes r ON r.tenant_id = u.tenant_id AND r.vehicle_id = u.vehicle_id
WHERE u.status = 'installed' AND r.is_active
ORDER BY u.id, r.id;

-- name: ConfigStops :many
-- Ingest → config publisher: the active stops, in order, of those routes (route geofences).
SELECT r.id AS route_id, st.lat, st.lon, st.radius_m
FROM bus_units u
JOIN routes r ON r.tenant_id = u.tenant_id AND r.vehicle_id = u.vehicle_id
JOIN stops st ON st.tenant_id = r.tenant_id AND st.route_id = r.id
WHERE u.status = 'installed' AND r.is_active AND st.is_active
ORDER BY r.id, st.seq;

-- name: ConfigRosterCards :many
-- Ingest → config publisher: the roster of each installed unit (docs/03 vehicle_rosters): the current cards of active
-- transport students on the active routes of its bus, in its school. Full name here; the unit gets the first name.
SELECT DISTINCT u.id AS unit_id, c.uid, s.name
FROM bus_units u
JOIN routes r ON r.tenant_id = u.tenant_id AND r.vehicle_id = u.vehicle_id AND r.is_active
JOIN students s ON s.tenant_id = u.tenant_id AND (s.to_route_id = r.id OR s.from_route_id = r.id)
               AND s.status = 'active' AND s.transport
JOIN rfid_cards c ON c.tenant_id = s.tenant_id AND c.student_id = s.id AND c.revoked_at IS NULL
WHERE u.status = 'installed'
ORDER BY u.id, s.name, c.uid;

-- name: ConfigTrips :many
-- Ingest → config publisher: the trip running now on each installed unit's bus (the newest started one).
SELECT DISTINCT ON (u.id) u.id AS unit_id, t.id, t.route_id
FROM bus_units u
JOIN trips t ON t.tenant_id = u.tenant_id AND t.vehicle_id = u.vehicle_id
WHERE u.status = 'installed' AND t.status = 'started'
ORDER BY u.id, t.started_at DESC NULLS LAST, t.id DESC;

-- name: ConfigRouteTrips :many
-- Ingest → config publisher: routes[].trip (M4.2b), the trip each installed unit may start itself on each active
-- route of its bus: the one running on the route (dated yesterday or today IST), else today's scheduled one.
-- Cancelled and completed trips never count.
SELECT DISTINCT ON (r.id) r.id AS route_id, t.id
FROM bus_units u
JOIN routes r ON r.tenant_id = u.tenant_id AND r.vehicle_id = u.vehicle_id AND r.is_active
JOIN trips t ON t.tenant_id = r.tenant_id AND t.route_id = r.id AND t.vehicle_id = u.vehicle_id
            AND ((t.status = 'started' AND t.service_date + 1 >= @today::date)
                 OR (t.status = 'scheduled' AND t.service_date = @today::date))
WHERE u.status = 'installed'
ORDER BY r.id, (t.status = 'started') DESC, t.service_date DESC, t.id DESC;

-- name: SetUnitConfig :one
-- Ingest → config publisher: a new config for the unit (its hash changed) takes the next cfgVer. No row = the hash is
-- already stored (another ingest got there first: keep its ver).
UPDATE bus_units SET cfg_ver = cfg_ver + 1, cfg_hash = @cfg_hash::bytea
WHERE id = @id::bigint AND cfg_hash IS DISTINCT FROM @cfg_hash::bytea
RETURNING cfg_ver;

-- name: EnqueueUnitCommand :one
-- Platform → a command for a unit (admin, trips: M4.2). cmd is command.v1 without id (ingest adds "c<id>").
INSERT INTO unit_commands (unit_id, cmd, created_by)
VALUES (@unit_id::bigint, @cmd::jsonb, sqlc.narg(created_by)::bigint)
RETURNING id;

-- name: ExpireUnitCommands :execrows
-- Ingest → downlink: open commands whose cmd.exp has passed are expired (a late TRIP_START would be wrong).
UPDATE unit_commands SET status = 'expired'
WHERE status IN ('queued', 'sent') AND (cmd->>'exp')::bigint <= @now_unix::bigint;

-- name: QueuedUnitCommands :many
-- Ingest → downlink: queued commands of the connected units, oldest first per unit.
SELECT id, unit_id, cmd FROM unit_commands
WHERE status = 'queued' AND unit_id = ANY(@unit_ids::bigint[])
ORDER BY unit_id, id
LIMIT 500;

-- name: MarkUnitCommandSent :exec
-- Ingest → downlink: the command was handed to the broker for the unit.
UPDATE unit_commands SET status = 'sent', sent_at = @sent_at::timestamptz
WHERE id = @id::bigint AND status = 'queued';

-- name: AckUnitCommand :execrows
-- Ingest → ack from the unit: only its own command, only once (a resent ack changes nothing).
UPDATE unit_commands
SET status = CASE WHEN @ok::boolean THEN 'acked' ELSE 'failed' END, acked_at = @acked_at::timestamptz,
    result = @result::jsonb
WHERE id = @id::bigint AND unit_id = @unit_id::bigint AND status IN ('queued', 'sent');
