-- M2.4: roster version per bus (docs/schema.sql vehicle_rosters, docs/13 §6 roster.ver). New tenant table with
-- forced RLS and the tenant_isolation policy; sf_app gets no DELETE. A global sequence gives versions that only go
-- up across buses. No existing table or data changes.

-- +goose Up
CREATE SEQUENCE roster_ver_seq;
CREATE TABLE vehicle_rosters (
    id          bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    tenant_id   bigint  NOT NULL REFERENCES tenants(id),
    vehicle_id  bigint  NOT NULL,
    ver         bigint  NOT NULL,
    changed_at  timestamptz NOT NULL DEFAULT now(),
    UNIQUE (tenant_id, id),
    UNIQUE (tenant_id, vehicle_id),
    FOREIGN KEY (tenant_id, vehicle_id) REFERENCES vehicles (tenant_id, id)
);

ALTER TABLE vehicle_rosters ENABLE ROW LEVEL SECURITY;
ALTER TABLE vehicle_rosters FORCE ROW LEVEL SECURITY;
CREATE POLICY tenant_isolation ON vehicle_rosters
    USING (tenant_id = app_tenant()) WITH CHECK (tenant_id = app_tenant());

-- sf_platform before sf_app, as in docs/schema.sql, so the dumped ACLs match (make schema-diff).
GRANT SELECT, INSERT, UPDATE, DELETE ON vehicle_rosters TO sf_platform;
GRANT USAGE, SELECT ON SEQUENCE roster_ver_seq, vehicle_rosters_id_seq TO sf_platform;
GRANT SELECT, INSERT, UPDATE ON vehicle_rosters TO sf_app;
GRANT USAGE, SELECT ON SEQUENCE roster_ver_seq, vehicle_rosters_id_seq TO sf_app;

-- +goose Down
DROP TABLE vehicle_rosters;
DROP SEQUENCE roster_ver_seq;
