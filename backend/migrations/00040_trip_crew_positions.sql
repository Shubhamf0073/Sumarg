-- M8R.30: Driver/attendant phone GPS during a running trip (docs/02 A38, docs/09 V39). Stored strictly apart from
-- bus tracker positions (`positions` / `vehicle_live`), used only for the M8R.29 campus-return trip-end check, and
-- purged on each school's `position_retention_days` (docs/05 §9, docs/07 §3). Expand only.

-- +goose Up
CREATE TABLE IF NOT EXISTS trip_crew_positions (
    id           bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    tenant_id    bigint  NOT NULL REFERENCES tenants(id),
    trip_id      bigint  NOT NULL,
    crew_id      bigint  NOT NULL,
    at           timestamptz NOT NULL,
    received_at  timestamptz NOT NULL DEFAULT now(),
    lat          double precision NOT NULL CHECK (lat BETWEEN -90 AND 90),
    lon          double precision NOT NULL CHECK (lon BETWEEN -180 AND 180),
    accuracy_m   real CHECK (accuracy_m IS NULL OR accuracy_m >= 0),
    UNIQUE (tenant_id, id),
    UNIQUE (tenant_id, trip_id, crew_id, at),
    FOREIGN KEY (tenant_id, trip_id) REFERENCES trips (tenant_id, id),
    FOREIGN KEY (tenant_id, crew_id) REFERENCES crew (tenant_id, id)
);
CREATE INDEX IF NOT EXISTS trip_crew_positions_trip_at ON trip_crew_positions (tenant_id, trip_id, at DESC);
CREATE INDEX IF NOT EXISTS trip_crew_positions_at ON trip_crew_positions (at);

ALTER TABLE trip_crew_positions ENABLE ROW LEVEL SECURITY;
ALTER TABLE trip_crew_positions FORCE ROW LEVEL SECURITY;
DROP POLICY IF EXISTS tenant_isolation ON trip_crew_positions;
CREATE POLICY tenant_isolation ON trip_crew_positions
    USING (tenant_id = app_tenant()) WITH CHECK (tenant_id = app_tenant());

-- In schema.sql's order (sf_platform's blanket grants come first), so ACLs match schema-diff.
GRANT SELECT, INSERT, UPDATE, DELETE ON trip_crew_positions TO sf_platform;
GRANT USAGE, SELECT ON SEQUENCE trip_crew_positions_id_seq TO sf_platform;
GRANT SELECT, INSERT ON trip_crew_positions TO sf_app;
GRANT USAGE, SELECT ON SEQUENCE trip_crew_positions_id_seq TO sf_app;

-- +goose Down
DROP TABLE IF EXISTS trip_crew_positions;
