-- M2.5: school calendar for the daily trip job (docs/05 §1). tenant_settings gains school_days (ISO weekdays,
-- default Mon–Fri: a constant default, so no table rewrite); new tenant table holidays with forced RLS and the
-- tenant_isolation policy, removed by deleted_at (sf_app gets no DELETE). No existing data changes.

-- +goose Up
ALTER TABLE tenant_settings ADD COLUMN school_days smallint[] NOT NULL DEFAULT '{1,2,3,4,5}'
    CHECK (cardinality(school_days) BETWEEN 1 AND 7 AND school_days <@ '{1,2,3,4,5,6,7}'::smallint[]);

CREATE TABLE holidays (
    id             bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    tenant_id      bigint  NOT NULL REFERENCES tenants(id),
    on_date        date    NOT NULL,
    name           text    NOT NULL CHECK (length(name) BETWEEN 1 AND 80),
    created_by     bigint  NOT NULL,
    created_at     timestamptz NOT NULL DEFAULT now(),
    deleted_at     timestamptz,
    deleted_by     bigint,
    UNIQUE (tenant_id, id),
    FOREIGN KEY (tenant_id, created_by) REFERENCES users (tenant_id, id),
    FOREIGN KEY (tenant_id, deleted_by) REFERENCES users (tenant_id, id),
    CHECK ((deleted_at IS NULL) = (deleted_by IS NULL))
);
CREATE UNIQUE INDEX holidays_one_per_day ON holidays (tenant_id, on_date) WHERE deleted_at IS NULL;

ALTER TABLE holidays ENABLE ROW LEVEL SECURITY;
ALTER TABLE holidays FORCE ROW LEVEL SECURITY;
CREATE POLICY tenant_isolation ON holidays
    USING (tenant_id = app_tenant()) WITH CHECK (tenant_id = app_tenant());

-- sf_platform before sf_app, as in docs/schema.sql, so the dumped ACLs match (make schema-diff).
GRANT SELECT, INSERT, UPDATE, DELETE ON holidays TO sf_platform;
GRANT USAGE, SELECT ON SEQUENCE holidays_id_seq TO sf_platform;
GRANT SELECT, INSERT, UPDATE ON holidays TO sf_app;
GRANT USAGE, SELECT ON SEQUENCE holidays_id_seq TO sf_app;

-- +goose Down
DROP TABLE holidays;
ALTER TABLE tenant_settings DROP COLUMN school_days;
