-- M6.3: /admin → Units shows a unit's history from platform_audit_log (entity 'unit', newest first; human decision
-- 2026-12-18: no history table). CONCURRENTLY, so audited admin writes aren't blocked while it builds.

-- +goose NO TRANSACTION

-- +goose Up
-- Dropped first so a retry after a failed build rebuilds it instead of skipping an invalid one.
DROP INDEX CONCURRENTLY IF EXISTS platform_audit_entity;
CREATE INDEX CONCURRENTLY platform_audit_entity ON platform_audit_log (entity, entity_id, id);

-- +goose Down
DROP INDEX CONCURRENTLY IF EXISTS platform_audit_entity;
