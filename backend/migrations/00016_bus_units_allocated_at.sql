-- M3.2 follow-up: a unit keeps unsent fixes in its journal and replays them after it reconnects, so a unit returned
-- by one school and allocated to another (or moved to another bus) could replay old positions that ingest would
-- stamp with its new school or bus. bus_units.allocated_at (when it joined its current school) and installed_at (on
-- its current bus) bound what ingest accepts: earlier fixes are refused / stored without bus and trip.
-- bus_units is small (one row per unit; none shipped yet): the backfill and the two CHECKs scan it once under a brief
-- ACCESS EXCLUSIVE lock. RLS, policies and grants unchanged (sf_app's column grant does not include the new column).

-- +goose Up
ALTER TABLE bus_units ADD COLUMN allocated_at timestamptz;
UPDATE bus_units SET allocated_at = COALESCE(installed_at, created_at)
WHERE status IN ('allocated', 'installed', 'repair');
UPDATE bus_units SET installed_at = created_at WHERE status = 'installed' AND installed_at IS NULL;
ALTER TABLE bus_units ADD CONSTRAINT bus_units_allocated_at
    CHECK (status NOT IN ('allocated','installed','repair') OR allocated_at IS NOT NULL);
ALTER TABLE bus_units ADD CONSTRAINT bus_units_installed_at CHECK (status <> 'installed' OR installed_at IS NOT NULL);

-- +goose Down
ALTER TABLE bus_units DROP CONSTRAINT bus_units_installed_at;
ALTER TABLE bus_units DROP CONSTRAINT bus_units_allocated_at;
ALTER TABLE bus_units DROP COLUMN allocated_at;
