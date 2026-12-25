-- M8R.14: Rev R "not on the bus" (docs/05 §3, docs/09 V22). Alert kind not_on_bus (a route student not marked absent
-- and not found on any of the school's buses), and trip_not_boarded (distinct from parent absences; cleared on a later
-- read on another bus). Expand only: old code never writes the new kind and ignores the table.

-- +goose NO TRANSACTION

-- +goose Up
-- The widened CHECK goes in under a new name NOT VALID, is validated (SHARE UPDATE EXCLUSIVE only), then replaces
-- the old one: alerts is never without a check. ACCESS EXCLUSIVE steps are metadata only and give up after 5 s.
SET lock_timeout = '5s';
ALTER TABLE alerts DROP CONSTRAINT IF EXISTS alerts_kind_check_m8r14;
ALTER TABLE alerts ADD CONSTRAINT alerts_kind_check_m8r14
    CHECK (kind IN ('sos','overspeed','route_deviation','late_start','delay','unit_offline','power_cut','tamper',
                    'not_dropped','unknown_card','inspection_failed','left_on_bus','not_on_bus')) NOT VALID;
RESET lock_timeout;
ALTER TABLE alerts VALIDATE CONSTRAINT alerts_kind_check_m8r14;
SET lock_timeout = '5s';
ALTER TABLE alerts DROP CONSTRAINT IF EXISTS alerts_kind_check;
ALTER TABLE alerts RENAME CONSTRAINT alerts_kind_check_m8r14 TO alerts_kind_check;
RESET lock_timeout;

CREATE TABLE IF NOT EXISTS trip_not_boarded (
    id                 bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    tenant_id          bigint  NOT NULL REFERENCES tenants(id),
    trip_id            bigint  NOT NULL,
    student_id         bigint  NOT NULL,
    at                 timestamptz NOT NULL,
    cleared_at         timestamptz,
    cleared_vehicle_id bigint,
    cleared_trip_id    bigint,
    created_at         timestamptz NOT NULL DEFAULT now(),
    UNIQUE (tenant_id, id),
    UNIQUE (tenant_id, trip_id, student_id),
    FOREIGN KEY (tenant_id, trip_id)            REFERENCES trips (tenant_id, id),
    FOREIGN KEY (tenant_id, student_id)         REFERENCES students (tenant_id, id),
    FOREIGN KEY (tenant_id, cleared_vehicle_id) REFERENCES vehicles (tenant_id, id),
    FOREIGN KEY (tenant_id, cleared_trip_id)    REFERENCES trips (tenant_id, id)
);
CREATE INDEX IF NOT EXISTS trip_not_boarded_open ON trip_not_boarded (tenant_id, student_id) WHERE cleared_at IS NULL;

ALTER TABLE trip_not_boarded ENABLE ROW LEVEL SECURITY;
ALTER TABLE trip_not_boarded FORCE ROW LEVEL SECURITY;
DROP POLICY IF EXISTS tenant_isolation ON trip_not_boarded;
CREATE POLICY tenant_isolation ON trip_not_boarded
    USING (tenant_id = app_tenant()) WITH CHECK (tenant_id = app_tenant());

-- In schema.sql's order (sf_platform's blanket grants come first), so the ACLs read the same.
GRANT SELECT, INSERT, UPDATE, DELETE ON trip_not_boarded TO sf_platform;
GRANT USAGE, SELECT ON SEQUENCE trip_not_boarded_id_seq TO sf_platform;
GRANT SELECT, UPDATE (cleared_at, cleared_vehicle_id, cleared_trip_id) ON trip_not_boarded TO sf_app;
GRANT USAGE, SELECT ON SEQUENCE trip_not_boarded_id_seq TO sf_app;

SET lock_timeout = '5s';
ALTER TABLE trips ADD COLUMN IF NOT EXISTS not_on_bus_judged_at timestamptz;
RESET lock_timeout;

-- M8R.14: speeds up same-window no_trip read lookups for phone-less buses.
-- Dropped first: a failed CONCURRENTLY build leaves an INVALID index that IF NOT EXISTS would keep.
DROP INDEX CONCURRENTLY IF EXISTS unit_events_no_trip_reads;
CREATE INDEX CONCURRENTLY IF NOT EXISTS unit_events_no_trip_reads ON unit_events (tenant_id, at)
    WHERE trip_id IS NULL AND kind IN ('DOOR', 'TAP', 'SCAN');

-- +goose Down
-- Local/dev only. The old CHECK is added first under a new name, so a not_on_bus alert stops the Down before
-- anything is dropped.
ALTER TABLE alerts ADD CONSTRAINT alerts_kind_check_pre_m8r14
    CHECK (kind IN ('sos','overspeed','route_deviation','late_start','delay','unit_offline','power_cut','tamper',
                    'not_dropped','unknown_card','inspection_failed','left_on_bus'));
ALTER TABLE alerts DROP CONSTRAINT alerts_kind_check;
ALTER TABLE alerts RENAME CONSTRAINT alerts_kind_check_pre_m8r14 TO alerts_kind_check;
DROP INDEX CONCURRENTLY IF EXISTS unit_events_no_trip_reads;
ALTER TABLE trips DROP COLUMN IF EXISTS not_on_bus_judged_at;
DROP TABLE IF EXISTS trip_not_boarded;
