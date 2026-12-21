-- /admin → Units (M6.3; docs/04 "Admin", docs/05 §13, docs/12 §9). Platform pool (BYPASSRLS): every statement that
-- touches a school's rows names the tenant. Lifecycle stock → allocated → installed → repair → stock / retired; the
-- allowed moves are the WHERE clauses (0 rows → 404 or 409 in Go). Ingest notices a unit's new school, bus or status
-- on its next config pass and drops or refuses its connection (downlink.dropMoved, hook UnitForAuth).

-- name: AdminListUnits :many
-- Units list: newest id first, paged by id (before; limit+1); filters exact; q matches the uid, IMEI or ICCID start.
-- last_status for the online/health column (M8R.12).
SELECT u.id, u.uid, u.hw_rev, u.imei, u.iccid, u.fw_version, u.fw_channel, u.status, u.last_seen_at, u.tenant_id,
       t.display_name AS school, u.vehicle_id, v.label AS bus, v.reg_no, u.last_status
FROM bus_units u
LEFT JOIN tenants t  ON t.id = u.tenant_id
LEFT JOIN vehicles v ON v.tenant_id = u.tenant_id AND v.id = u.vehicle_id
WHERE (sqlc.narg(before)::bigint IS NULL OR u.id < sqlc.narg(before)::bigint)
  AND (sqlc.narg(status)::text IS NULL OR u.status = sqlc.narg(status)::text)
  AND (sqlc.narg(tenant_id)::bigint IS NULL OR u.tenant_id = sqlc.narg(tenant_id)::bigint)
  AND (sqlc.narg(q)::text IS NULL OR u.uid LIKE sqlc.narg(q)::text || '%' OR u.imei LIKE sqlc.narg(q)::text || '%'
       OR u.iccid LIKE sqlc.narg(q)::text || '%')
ORDER BY u.id DESC
LIMIT @lim::int;

-- name: AdminGetUnit :one
-- Unit page: the unit with its school, bus and last status message.
SELECT u.id, u.uid, u.hw_rev, u.imei, u.iccid, u.fw_version, u.fw_channel, u.status, u.last_seen_at, u.tenant_id,
       t.display_name AS school, u.vehicle_id, v.label AS bus, v.reg_no, u.allocated_at, u.installed_at,
       u.last_status, u.created_at
FROM bus_units u
LEFT JOIN tenants t  ON t.id = u.tenant_id
LEFT JOIN vehicles v ON v.tenant_id = u.tenant_id AND v.id = u.vehicle_id
WHERE u.id = @id;

-- name: AdminUnitHistory :many
-- Unit page → history: the unit's audited changes, newest first (docs/05 §13; human decision 2026-12-18: no table).
SELECT id, at, actor_name, action, summary, changes, tenant_id
FROM platform_audit_log
WHERE entity = 'unit' AND entity_id = @unit_id
ORDER BY id DESC
LIMIT 50;

-- name: AdminUnitCommands :many
-- Unit page → commands: the last 50, newest first.
SELECT id, (cmd->>'type')::text AS type, status, created_at, sent_at, acked_at, result
FROM unit_commands
WHERE unit_id = @unit_id
ORDER BY id DESC
LIMIT 50;

-- name: AdminLockUnit :one
-- Every unit change: the unit, locked (no row → 404).
SELECT id, uid, status, tenant_id, vehicle_id FROM bus_units WHERE id = @id FOR UPDATE;

-- name: AdminProvisionUnit :one
-- Provision: a unit registered from the station enters stock; only the secret's argon2id hash is kept.
INSERT INTO bus_units (uid, hw_rev, imei, iccid, secret_hash, status)
VALUES (@uid, @hw_rev, sqlc.narg(imei), sqlc.narg(iccid), @secret_hash, 'stock')
RETURNING id;

-- name: AdminAllocateUnit :execrows
-- Allocate: a stock unit joins a school (allocated_at bounds the journal fixes ingest accepts, docs/05 §13).
UPDATE bus_units SET status = 'allocated', tenant_id = @tenant_id, vehicle_id = NULL, allocated_at = now(),
                     installed_at = NULL
WHERE id = @id AND status = 'stock';

-- name: AdminSchoolExists :one
-- Allocate: the school, not cancelled (no row → 404).
SELECT id FROM tenants WHERE id = @id AND status <> 'cancelled';

-- name: AdminSchoolVehicle :one
-- Install: a bus of the unit's school, not retired (no row → 404).
SELECT id FROM vehicles WHERE tenant_id = @tenant_id AND id = @id AND status <> 'retired';

-- name: AdminInstalledOnVehicle :one
-- Install: the unit already installed on that bus, if any (→ 409, use replace).
SELECT id FROM bus_units WHERE tenant_id = @tenant_id AND vehicle_id = @vehicle_id AND status = 'installed';

-- name: AdminInstallUnit :execrows
-- Install / replace: an allocated unit goes on its school's bus (installed_at: earlier fixes get no bus, §13).
UPDATE bus_units SET status = 'installed', vehicle_id = @vehicle_id, installed_at = now()
WHERE id = @id AND tenant_id = @tenant_id AND status = 'allocated';

-- name: AdminUnitToRepair :execrows
-- Replace: the old unit leaves its bus for repair (it stays the school's until returned to stock).
UPDATE bus_units SET status = 'repair', vehicle_id = NULL, installed_at = NULL
WHERE id = @id AND status = 'installed';

-- name: AdminReturnUnit :execrows
-- Return to stock: a repaired or unused unit leaves its school with a new station secret (re-provisioned, journal
-- wiped, docs/05 §13).
UPDATE bus_units SET status = 'stock', tenant_id = NULL, vehicle_id = NULL, allocated_at = NULL, installed_at = NULL,
                     secret_hash = @secret_hash, cfg_ver = 0, cfg_hash = NULL
WHERE id = @id AND status IN ('allocated', 'repair');

-- name: AdminRetireUnit :execrows
-- Retire: final; ingest refuses it from now on (a stolen or dead unit). Its school stays for the history.
UPDATE bus_units SET status = 'retired', vehicle_id = NULL, installed_at = NULL
WHERE id = @id AND status <> 'retired';

-- name: AdminMoveBusTrips :execrows
-- Install / replace / retire: the bus's trips not yet over (today IST on) take the bus's unit now (null: none).
UPDATE trips SET unit_id = sqlc.narg(unit_id)::bigint, version = version + 1
WHERE tenant_id = @tenant_id AND vehicle_id = @vehicle_id AND status IN ('scheduled', 'started')
  AND service_date >= (now() AT TIME ZONE 'Asia/Kolkata')::date
  AND unit_id IS DISTINCT FROM sqlc.narg(unit_id)::bigint;

-- name: AdminRunningTripOfBus :one
-- Replace / retire: the bus's running trip, locked (the old unit can't end it any more, docs/05 §13).
SELECT id FROM trips WHERE tenant_id = @tenant_id AND vehicle_id = @vehicle_id AND status = 'started' FOR UPDATE;

-- name: AdminEndTrip :execrows
-- Replace / retire: the running trip is closed by the server now (ended_by admin). No "arrived" push: the children
-- may still be on the bus.
UPDATE trips SET status = 'completed', ended_at = greatest(now(), started_at), ended_by = 'admin', version = version + 1
WHERE tenant_id = @tenant_id AND id = @id AND status = 'started';

-- name: AdminAuditUnit :exec
-- Every unit change → platform_audit_log (entity 'unit'; tenant null while in stock).
INSERT INTO platform_audit_log (platform_user_id, actor_name, action, tenant_id, entity, entity_id, summary, changes,
                                ip, request_id)
VALUES (@platform_user_id, @actor_name, @action, sqlc.narg(tenant_id), 'unit', @unit_id, @summary, sqlc.narg(changes),
        sqlc.narg(ip), sqlc.narg(request_id));

-- name: AdminNow :one
-- Send command: the database's time, for the command's expiry (exp = now + 24 h).
SELECT now()::timestamptz AS now;

-- name: AdminSchoolBuses :many
-- Unit page → install: the school's buses (not retired), each with the uid installed on it, if any.
SELECT v.id, v.label, v.reg_no, u.uid AS installed_uid
FROM vehicles v
LEFT JOIN bus_units u ON u.tenant_id = v.tenant_id AND u.vehicle_id = v.id AND u.status = 'installed'
WHERE v.tenant_id = @tenant_id AND v.status <> 'retired'
ORDER BY v.label, v.id;

-- name: AdminSpareUnits :many
-- Unit page → replace: the school's allocated units (spares to swap in).
SELECT id, uid FROM bus_units WHERE tenant_id = @tenant_id AND status = 'allocated' ORDER BY uid;

-- name: AdminExpireUnitCommands :execrows
-- Replace (old unit) / return / retire: the unit's open commands are dropped, never delivered later — a returned
-- unit must not get its old school's TRIP_START/END or a stale reset at its next school (docs/05 §13).
UPDATE unit_commands SET status = 'expired' WHERE unit_id = @unit_id AND status IN ('queued', 'sent');
