-- Worker → retention (M3.7, docs/05 §9, docs/07 §3). Platform pool (BYPASSRLS): every query on a tenant table names
-- the school; unit_rejects is platform-only (no tenant_id) and is purged across units by design. Cutoffs
-- and now come from the worker's clock.

-- name: RetentionSchools :many
-- Worker → retention round: every school's retention (the defaults, 30 days, where it has no settings row yet).
SELECT t.id AS tenant_id,
       coalesce(s.position_retention_days, 30)::int AS position_days,
       coalesce(s.photo_retention_days, 30)::int AS photo_days
FROM tenants t
LEFT JOIN tenant_settings s ON s.tenant_id = t.id
ORDER BY t.id;

-- name: DropOldPositionPartitions :one
-- Worker → retention round: drops the daily positions partitions older than keep_days (the longest retention of
-- any school; each school's own shorter retention is applied by PurgePositions). Returns how many it dropped.
SELECT drop_old_position_partitions(@keep_days::int)::int AS dropped;

-- name: PurgePositions :execrows
-- Worker → retention round: every school's raw positions older than its own position_retention_days (cutoff per
-- school, from the worker: [{tenant_id, cutoff}]). latest_cutoff (the latest of the cutoffs) is a plain bound, so only the partitions older
-- than it are scanned: those between the shortest retention and the longest (older ones are dropped whole).
-- Cross-tenant by design: each row is matched to its own school's cutoff.
DELETE FROM positions p
USING jsonb_to_recordset(@schools::jsonb) AS r(tenant_id bigint, cutoff timestamptz)
WHERE p.tenant_id = r.tenant_id AND p.at < r.cutoff AND p.at < @latest_cutoff::timestamptz;

-- name: PurgeUnitEvents :execrows
-- Worker → retention round: unit events (they hold card uids) go with their school's raw positions.
DELETE FROM unit_events e
USING jsonb_to_recordset(@schools::jsonb) AS r(tenant_id bigint, cutoff timestamptz)
WHERE e.tenant_id = r.tenant_id AND e.at < r.cutoff AND e.at < @latest_cutoff::timestamptz;

-- name: PurgeTripCrewPositions :execrows
-- Worker → retention round (M8R.30, docs/07 §3): crew phone fixes expire with their school's raw positions.
DELETE FROM trip_crew_positions p
USING jsonb_to_recordset(@schools::jsonb) AS r(tenant_id bigint, cutoff timestamptz)
WHERE p.tenant_id = r.tenant_id AND p.at < r.cutoff AND p.at < @latest_cutoff::timestamptz;

-- name: ExpiredFiles :many
-- Worker → retention round: files past their expiry, and boarding and incident photos (M5.2) older than their
-- school's current photo_retention_days (a school that shortens it gets the shorter one for the photos it already has); a page
-- after after_id, so a file that can't be removed doesn't hold back the rest.
SELECT f.id, f.tenant_id, f.storage_key FROM files f
JOIN jsonb_to_recordset(@schools::jsonb) AS r(tenant_id bigint, photo_cutoff timestamptz)
  ON r.tenant_id = f.tenant_id
WHERE f.deleted_at IS NULL AND f.id > @after_id::bigint
  AND (f.expires_at <= @now::timestamptz OR (f.kind IN ('boarding_photo', 'incident_photo') AND f.created_at <= r.photo_cutoff))
ORDER BY f.id
LIMIT @row_limit;

-- name: MarkFilesDeleted :execrows
-- Worker → retention round: the files whose bytes are gone from disk (the row stays: boardings point at it). Each
-- row is named by its school and id.
UPDATE files f SET deleted_at = @now::timestamptz
FROM jsonb_to_recordset(@files::jsonb) AS r(tenant_id bigint, id bigint)
WHERE f.tenant_id = r.tenant_id AND f.id = r.id AND f.deleted_at IS NULL;

-- name: PurgeUnitRejects :execrows
-- Worker → retention round: refused or held unit messages (positions, card uids, held tap photos) are kept no
-- longer than the unit's school keeps its positions (photos: its photos), and never past the unit leaving that
-- school: every row of a unit in stock or retired, and rows received before the unit's current allocation (a
-- previous school's). Cross-unit by design: the table has no tenant.
DELETE FROM unit_rejects r
USING bus_units u
LEFT JOIN tenant_settings s ON s.tenant_id = u.tenant_id
WHERE r.unit_id = u.id
  AND (u.tenant_id IS NULL OR u.status IN ('stock', 'retired') OR u.allocated_at IS NULL
       OR r.received_at < u.allocated_at
       OR r.received_at + interval '1 day' * CASE
              WHEN r.reason = 'pending_tap' THEN coalesce(s.photo_retention_days, 30)
              ELSE coalesce(s.position_retention_days, 30) END < @now::timestamptz);
