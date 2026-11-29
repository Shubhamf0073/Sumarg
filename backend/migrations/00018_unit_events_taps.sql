-- M3.4: ingest stores every unit event (unit_events, new tenant table: forced RLS, sf_app SELECT only — ingest
-- writes on the platform pool), turns taps into boardings / unknown_card alerts and SOS into alerts, and stores the
-- tap photo (files.source_key = "<unit uid>:<seq>", so a resent photo is one file; alerts.photo_file_id for an
-- unknown card). rfid_cards_uid lets a replayed tap find the card that was valid at its time.
-- Existing tables: two nullable columns (no rewrite), one FK on a new all-null column (validated instantly), two
-- indexes on small tables (rfid_cards ≈ 750 rows per school; files_source is partial on the new null column).

-- +goose Up
CREATE TABLE unit_events (
    id             bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    tenant_id      bigint  NOT NULL REFERENCES tenants(id),
    unit_id        bigint  NOT NULL,                -- the unit that sent it; no FK: bus_units rows move to other
                                                    -- schools (invariant 4 allows only composite FKs), events stay
    vehicle_id     bigint,
    trip_id        bigint,
    seq            bigint  NOT NULL,
    kind           text    NOT NULL CHECK (kind ~ '^[A-Z_]{2,24}$'),
    at             timestamptz NOT NULL,
    lat            double precision,
    lon            double precision,
    d              jsonb   NOT NULL DEFAULT '{}',
    result         text    CHECK (result IN ('board','alight','duplicate','unknown_card','no_trip','alert')),
    source_key     text    NOT NULL,
    received_at    timestamptz NOT NULL,
    UNIQUE (tenant_id, id),
    UNIQUE (tenant_id, source_key),
    FOREIGN KEY (tenant_id, vehicle_id) REFERENCES vehicles (tenant_id, id),
    FOREIGN KEY (tenant_id, trip_id)    REFERENCES trips (tenant_id, id)
);
CREATE INDEX unit_events_vehicle_at ON unit_events (tenant_id, vehicle_id, at);
CREATE INDEX unit_events_at ON unit_events (at);

ALTER TABLE unit_events ENABLE ROW LEVEL SECURITY;
ALTER TABLE unit_events FORCE ROW LEVEL SECURITY;
CREATE POLICY tenant_isolation ON unit_events
    USING (tenant_id = app_tenant()) WITH CHECK (tenant_id = app_tenant());

GRANT SELECT, INSERT, UPDATE, DELETE ON unit_events TO sf_platform;
GRANT SELECT ON unit_events TO sf_app;                       -- written by ingest only
GRANT USAGE, SELECT ON SEQUENCE unit_events_id_seq TO sf_platform;
GRANT USAGE, SELECT ON SEQUENCE unit_events_id_seq TO sf_app;   -- like every sequence (schema.sql)

ALTER TABLE files ADD COLUMN source_key text;
CREATE UNIQUE INDEX files_source ON files (tenant_id, source_key) WHERE source_key IS NOT NULL;

ALTER TABLE alerts ADD COLUMN photo_file_id bigint,
    ADD FOREIGN KEY (tenant_id, photo_file_id) REFERENCES files (tenant_id, id);

CREATE INDEX rfid_cards_uid ON rfid_cards (tenant_id, uid, issued_at);

-- A TAP/SOS recorded before the unit's allocation is never handed to its school, but never lost either (invariant 5):
-- the batch is kept here for Previa staff. unit_rejects is small: the CHECK re-scan takes a brief lock.
ALTER TABLE unit_rejects DROP CONSTRAINT unit_rejects_reason_check,
    ADD CONSTRAINT unit_rejects_reason_check CHECK (reason IN ('invalid','did_mismatch','too_big','pending_events',
                                                               'before_allocation'));

-- +goose Down
ALTER TABLE unit_rejects DROP CONSTRAINT unit_rejects_reason_check,
    ADD CONSTRAINT unit_rejects_reason_check CHECK (reason IN ('invalid','did_mismatch','too_big','pending_events'));
DROP INDEX rfid_cards_uid;
ALTER TABLE alerts DROP COLUMN photo_file_id;
DROP INDEX files_source;
ALTER TABLE files DROP COLUMN source_key;
DROP TABLE unit_events;
