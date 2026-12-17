-- M5.2: the driver app's incident report is idempotent per Idempotency-Key (source_key
-- "app-incident:<user id>:<key>"). incidents is empty until M5.2, so the index is built in the migration's tx.

-- +goose Up
ALTER TABLE incidents ADD COLUMN source_key text;
CREATE UNIQUE INDEX incidents_source ON incidents (tenant_id, source_key) WHERE source_key IS NOT NULL;

-- +goose Down
DROP INDEX incidents_source;
ALTER TABLE incidents DROP COLUMN source_key;
