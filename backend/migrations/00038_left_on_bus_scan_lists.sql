-- M8R.13: Rev R empty-bus scans and campus lists (docs/05 §3). Alert kind left_on_bus (an empty-bus scan found
-- cards), and trip_scan_lists: a to-school trip's "arrived with" list and a from-school trip's departure scans,
-- kept with the trip (unit events expire). Expand only: old code never writes the new kind and ignores the table.

-- +goose NO TRANSACTION

-- +goose Up
-- The widened CHECK goes in under a new name NOT VALID, is validated (SHARE UPDATE EXCLUSIVE only), then replaces
-- the old one: alerts is never without a check. ACCESS EXCLUSIVE steps are metadata only and give up after 5 s.
SET lock_timeout = '5s';
ALTER TABLE alerts DROP CONSTRAINT IF EXISTS alerts_kind_check_m8r13;
ALTER TABLE alerts ADD CONSTRAINT alerts_kind_check_m8r13
    CHECK (kind IN ('sos','overspeed','route_deviation','late_start','delay','unit_offline','power_cut','tamper',
                    'not_dropped','unknown_card','inspection_failed','left_on_bus')) NOT VALID;
RESET lock_timeout;
ALTER TABLE alerts VALIDATE CONSTRAINT alerts_kind_check_m8r13;
SET lock_timeout = '5s';
ALTER TABLE alerts DROP CONSTRAINT IF EXISTS alerts_kind_check;
ALTER TABLE alerts RENAME CONSTRAINT alerts_kind_check_m8r13 TO alerts_kind_check;
RESET lock_timeout;

CREATE TABLE IF NOT EXISTS trip_scan_lists (
    id             bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    tenant_id      bigint  NOT NULL REFERENCES tenants(id),
    trip_id        bigint  NOT NULL,
    kind           text    NOT NULL CHECK (kind IN ('arrived','camp','dep')),
    event_id       bigint  NOT NULL,
    at             timestamptz NOT NULL,
    student_ids    bigint[] NOT NULL,
    unknown_cards  integer NOT NULL DEFAULT 0 CHECK (unknown_cards >= 0),
    known          boolean NOT NULL,
    created_at     timestamptz NOT NULL DEFAULT now(),
    UNIQUE (tenant_id, id),
    UNIQUE (tenant_id, trip_id, event_id),
    FOREIGN KEY (tenant_id, trip_id) REFERENCES trips (tenant_id, id)
);
CREATE UNIQUE INDEX IF NOT EXISTS trip_scan_lists_arrived ON trip_scan_lists (tenant_id, trip_id)
    WHERE kind = 'arrived';

ALTER TABLE trip_scan_lists ENABLE ROW LEVEL SECURITY;
ALTER TABLE trip_scan_lists FORCE ROW LEVEL SECURITY;
DROP POLICY IF EXISTS tenant_isolation ON trip_scan_lists;
CREATE POLICY tenant_isolation ON trip_scan_lists
    USING (tenant_id = app_tenant()) WITH CHECK (tenant_id = app_tenant());

-- In schema.sql's order (sf_platform's blanket grants come first), so the ACLs read the same.
GRANT SELECT, INSERT, UPDATE, DELETE ON trip_scan_lists TO sf_platform;
GRANT USAGE, SELECT ON SEQUENCE trip_scan_lists_id_seq TO sf_platform;
GRANT SELECT ON trip_scan_lists TO sf_app;                         -- written by ingest only
GRANT USAGE, SELECT ON SEQUENCE trip_scan_lists_id_seq TO sf_app;

-- Campus scans read before their from-school trip started (trip_id null), for the follow-up that attaches them.
-- Dropped first: a failed CONCURRENTLY build leaves an INVALID index that IF NOT EXISTS would keep (tiny to rebuild).
DROP INDEX CONCURRENTLY IF EXISTS unit_events_campus_no_trip;
CREATE INDEX CONCURRENTLY IF NOT EXISTS unit_events_campus_no_trip ON unit_events (at)
    WHERE kind = 'SCAN' AND trip_id IS NULL AND d->>'why' IN ('camp', 'dep');

-- +goose Down
-- Local/dev only. The old CHECK is added first under a new name, so a left_on_bus alert stops the Down before
-- anything is dropped.
ALTER TABLE alerts ADD CONSTRAINT alerts_kind_check_pre_m8r13
    CHECK (kind IN ('sos','overspeed','route_deviation','late_start','delay','unit_offline','power_cut','tamper',
                    'not_dropped','unknown_card','inspection_failed'));
ALTER TABLE alerts DROP CONSTRAINT alerts_kind_check;
ALTER TABLE alerts RENAME CONSTRAINT alerts_kind_check_pre_m8r13 TO alerts_kind_check;
DROP INDEX CONCURRENTLY IF EXISTS unit_events_campus_no_trip;
DROP TABLE IF EXISTS trip_scan_lists;
