-- M5.1b: server-side announcement reads (human decision 2026-12-17; docs/04 "Parent app"): a new tenant table of
-- (guardian, announcement) reads with forced RLS and the tenant_isolation policy; sf_app may only SELECT/INSERT
-- (append-only). Plus one open parent request per child per kind (human decision 2026-12-17): a partial unique
-- index on requests — nothing writes requests yet (no school is live), so the plain CREATE INDEX holds its lock
-- only briefly and cannot fail on duplicates.

-- +goose Up
CREATE TABLE announcement_reads (
    id               bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    tenant_id        bigint  NOT NULL REFERENCES tenants(id),
    guardian_id      bigint  NOT NULL,
    announcement_id  bigint  NOT NULL,
    read_at          timestamptz NOT NULL DEFAULT now(),
    UNIQUE (tenant_id, id),
    UNIQUE (tenant_id, guardian_id, announcement_id),
    FOREIGN KEY (tenant_id, guardian_id)     REFERENCES guardians (tenant_id, id),
    FOREIGN KEY (tenant_id, announcement_id) REFERENCES announcements (tenant_id, id)
);

ALTER TABLE announcement_reads ENABLE ROW LEVEL SECURITY;
ALTER TABLE announcement_reads FORCE ROW LEVEL SECURITY;
CREATE POLICY tenant_isolation ON announcement_reads
    USING (tenant_id = app_tenant()) WITH CHECK (tenant_id = app_tenant());

-- sf_platform before sf_app, as in docs/schema.sql, so the dumped ACLs match (make schema-diff).
GRANT SELECT, INSERT, UPDATE, DELETE ON announcement_reads TO sf_platform;
GRANT USAGE, SELECT ON SEQUENCE announcement_reads_id_seq TO sf_platform;
GRANT SELECT, INSERT ON announcement_reads TO sf_app;
GRANT USAGE, SELECT ON SEQUENCE announcement_reads_id_seq TO sf_app;

CREATE UNIQUE INDEX requests_one_open ON requests (tenant_id, student_id, kind) WHERE status = 'open';

-- +goose Down
DROP INDEX requests_one_open;
DROP TABLE announcement_reads;
