-- Incidents in the portal (M6.1; docs/04, docs/05 §4). Scope: the incident's trip's route campus, else its bus's;
-- neither → all-campus users only. The driver app files them (crew_app.sql).

-- name: ListIncidents :many
-- Portal → Incidents: newest first, paged by id (before; limit+1); status 'active' = open + in progress, 'any' (the
-- row after a change).
SELECT i.id, i.kind, i.description, i.status, i.at, i.trip_id, i.vehicle_id, v.label AS bus_label,
       r.id AS route_id, r.code AS route_code, i.reported_by, u.name AS reporter_name,
       cardinality(i.photo_file_ids)::int AS photos, i.resolution
FROM incidents i
JOIN users u         ON u.tenant_id = i.tenant_id AND u.id = i.reported_by
LEFT JOIN vehicles v ON v.tenant_id = i.tenant_id AND v.id = i.vehicle_id
LEFT JOIN trips t    ON t.tenant_id = i.tenant_id AND t.id = i.trip_id
LEFT JOIN routes r   ON r.tenant_id = t.tenant_id AND r.id = t.route_id
WHERE CASE @status::text WHEN 'active' THEN i.status IN ('open', 'in_progress') WHEN 'any' THEN true
                         ELSE i.status = @status::text END
  AND (sqlc.narg(before)::bigint IS NULL OR i.id < sqlc.narg(before)::bigint)
  AND (sqlc.narg(scope)::bigint IS NULL OR coalesce(r.campus_id, v.campus_id) = sqlc.narg(scope)::bigint)
ORDER BY i.id DESC
LIMIT @lim::int;

-- name: IncidentInScope :one
-- Portal → incident status: the incident of the caller's scope, locked (no row → 404).
SELECT i.id, i.status
FROM incidents i
LEFT JOIN vehicles v ON v.tenant_id = i.tenant_id AND v.id = i.vehicle_id
LEFT JOIN trips t    ON t.tenant_id = i.tenant_id AND t.id = i.trip_id
LEFT JOIN routes r   ON r.tenant_id = t.tenant_id AND r.id = t.route_id
WHERE i.id = @id::bigint
  AND (sqlc.narg(scope)::bigint IS NULL OR coalesce(r.campus_id, v.campus_id) = sqlc.narg(scope)::bigint)
FOR UPDATE OF i;

-- name: SetIncidentStatus :execrows
-- Portal → incident status: only from the status the user saw (0 rows → 409 incident_changed).
UPDATE incidents SET status = @status::text, resolution = coalesce(sqlc.narg(resolution)::text, resolution)
WHERE id = @id::bigint AND status = @from_status::text;
