-- School portal: Fleet → Vehicles (docs/04 "School portal", docs/05 §2). RLS limits every query to the session's
-- school; the scope parameter is the campus-scoped user's own campus (null = all campuses), never a tenant filter.

-- name: ListVehicles :many
-- Vehicles list, paged by id (limit+1).
SELECT *
FROM vehicles
WHERE id > @after::bigint
  AND (sqlc.narg(scope)::bigint IS NULL OR campus_id = sqlc.narg(scope)::bigint)
ORDER BY id
LIMIT @lim::int;

-- name: GetVehicle :one
-- Vehicle detail / edit form. No row = not this school's, or out of the user's scope (→ 404).
SELECT *
FROM vehicles
WHERE id = @id
  AND (sqlc.narg(scope)::bigint IS NULL OR campus_id = sqlc.narg(scope)::bigint);

-- name: CreateVehicle :one
-- Add vehicle.
INSERT INTO vehicles (tenant_id, campus_id, reg_no, label, make_model, seats, ownership, contractor_name,
                      fitness_expiry, insurance_expiry, permit_expiry, puc_expiry, vltd_vendor, status)
VALUES (app_tenant(), @campus_id, @reg_no, @label, @make_model, @seats, @ownership, sqlc.narg(contractor_name),
        sqlc.narg(fitness_expiry), sqlc.narg(insurance_expiry), sqlc.narg(permit_expiry), sqlc.narg(puc_expiry),
        sqlc.narg(vltd_vendor), @status)
RETURNING *;

-- name: UpdateVehicle :one
-- Edit vehicle, conditional on the version the form was loaded with. No row = gone or changed meanwhile.
UPDATE vehicles
SET campus_id = @campus_id, reg_no = @reg_no, label = @label, make_model = @make_model, seats = @seats,
    ownership = @ownership, contractor_name = sqlc.narg(contractor_name),
    fitness_expiry = sqlc.narg(fitness_expiry), insurance_expiry = sqlc.narg(insurance_expiry),
    permit_expiry = sqlc.narg(permit_expiry), puc_expiry = sqlc.narg(puc_expiry),
    vltd_vendor = sqlc.narg(vltd_vendor), status = @status, version = version + 1
WHERE id = @id AND version = @version
RETURNING *;
