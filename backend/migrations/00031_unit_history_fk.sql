-- M6.3 (human decision 2026-12-18): trips and boardings point at the physical unit only. bus_units.tenant_id is the
-- unit's *current* school (docs/05 §13: repaired units return to stock and go to another school), so the composite
-- FK (tenant_id, unit_id) → bus_units (tenant_id, id) made a unit that ever ran a trip impossible to move. History
-- keeps naming the unit; which school a row belongs to is the row's own tenant_id.
-- The school check moves to a trigger that fires only when unit_id is set or changed: a new or changed unit_id must
-- be a unit of the row's school *now*; old rows keep their unit after it moves on.
--
-- NO TRANSACTION: each statement commits on its own, so the FK swap holds its lock only for the catalog change and
-- VALIDATE scans without blocking writes (goose would otherwise hold the ALTER's lock until the end).

-- +goose NO TRANSACTION

-- +goose Up
-- +goose StatementBegin
CREATE OR REPLACE FUNCTION unit_of_row_tenant() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    IF NEW.unit_id IS NOT NULL AND NOT EXISTS (
        SELECT 1 FROM bus_units WHERE id = NEW.unit_id AND tenant_id = NEW.tenant_id) THEN
        RAISE EXCEPTION 'unit % is not a unit of school %', NEW.unit_id, NEW.tenant_id
            USING ERRCODE = 'foreign_key_violation';
    END IF;
    RETURN NEW;
END $$;
-- +goose StatementEnd
DROP TRIGGER IF EXISTS trips_unit_of_tenant ON trips;
CREATE TRIGGER trips_unit_of_tenant BEFORE INSERT OR UPDATE OF unit_id ON trips
    FOR EACH ROW EXECUTE FUNCTION unit_of_row_tenant();
DROP TRIGGER IF EXISTS boardings_unit_of_tenant ON boardings;
CREATE TRIGGER boardings_unit_of_tenant BEFORE INSERT OR UPDATE OF unit_id ON boardings
    FOR EACH ROW EXECUTE FUNCTION unit_of_row_tenant();
SET lock_timeout = '5s';
ALTER TABLE trips DROP CONSTRAINT IF EXISTS trips_tenant_id_unit_id_fkey, DROP CONSTRAINT IF EXISTS trips_unit_id_fkey,
    ADD CONSTRAINT trips_unit_id_fkey FOREIGN KEY (unit_id) REFERENCES bus_units (id) NOT VALID;
ALTER TABLE boardings DROP CONSTRAINT IF EXISTS boardings_tenant_id_unit_id_fkey,
    DROP CONSTRAINT IF EXISTS boardings_unit_id_fkey, ADD CONSTRAINT boardings_unit_id_fkey FOREIGN KEY (unit_id) REFERENCES bus_units (id) NOT VALID;
RESET lock_timeout;
ALTER TABLE trips VALIDATE CONSTRAINT trips_unit_id_fkey;
ALTER TABLE boardings VALIDATE CONSTRAINT boardings_unit_id_fkey;

-- +goose Down
-- Local/dev only (docs/06 §8). Re-adding the composite FK fails once a unit has moved school after running a trip —
-- the case this migration exists for; NOT VALID so Down still runs, and it guards new rows only.
ALTER TABLE trips DROP CONSTRAINT IF EXISTS trips_unit_id_fkey,
    ADD CONSTRAINT trips_tenant_id_unit_id_fkey FOREIGN KEY (tenant_id, unit_id) REFERENCES bus_units (tenant_id, id) NOT VALID;
ALTER TABLE boardings DROP CONSTRAINT IF EXISTS boardings_unit_id_fkey,
    ADD CONSTRAINT boardings_tenant_id_unit_id_fkey FOREIGN KEY (tenant_id, unit_id) REFERENCES bus_units (tenant_id, id) NOT VALID;
DROP TRIGGER IF EXISTS trips_unit_of_tenant ON trips;
DROP TRIGGER IF EXISTS boardings_unit_of_tenant ON boardings;
DROP FUNCTION IF EXISTS unit_of_row_tenant();
