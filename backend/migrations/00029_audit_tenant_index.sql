-- M6.2: the portal's audit trail lists a school's audit_log newest first, paged by id (docs/04 GET /school/audit).
-- audit_log is shared by every school and only had (tenant_id, entity, entity_id, at); without this the list walks
-- the primary key across all schools. CONCURRENTLY, so audited writes aren't blocked while it builds.

-- +goose NO TRANSACTION

-- +goose Up
-- Dropped first so a retry after a failed build rebuilds it instead of skipping an invalid one.
DROP INDEX CONCURRENTLY IF EXISTS audit_tenant_id;
CREATE INDEX CONCURRENTLY audit_tenant_id ON audit_log (tenant_id, id);

-- +goose Down
DROP INDEX CONCURRENTLY IF EXISTS audit_tenant_id;
