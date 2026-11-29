-- M3.2: unit messages ingest refuses (schema / wrong did) are kept raw instead of dropped: a refused telemetry batch
-- may hold TAP or SOS events (invariant 5), and the unit deletes it from its journal once it has the PUBACK.
-- New platform-only table (no tenant_id: the school is the unit's; no sf_app grant). Nothing existing changes.

-- +goose Up
CREATE TABLE unit_rejects (
    id            bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    unit_id       bigint  NOT NULL REFERENCES bus_units(id),
    channel       text    NOT NULL CHECK (channel IN ('telemetry','status','ack')),
    reason        text    NOT NULL CHECK (reason IN ('invalid','did_mismatch','too_big')),
    location      text,
    payload       bytea   NOT NULL,
    received_at   timestamptz NOT NULL,
    replayed_at   timestamptz
);
CREATE INDEX unit_rejects_unit ON unit_rejects (unit_id, received_at);
GRANT SELECT, INSERT, UPDATE, DELETE ON unit_rejects TO sf_platform;
GRANT USAGE, SELECT ON SEQUENCE unit_rejects_id_seq TO sf_platform;
-- Like every sequence (schema.sql grants them all to sf_app); without a table grant it opens nothing.
GRANT USAGE, SELECT ON SEQUENCE unit_rejects_id_seq TO sf_app;

-- +goose Down
DROP TABLE unit_rejects;
