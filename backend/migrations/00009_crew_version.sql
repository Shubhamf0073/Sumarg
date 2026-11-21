-- M1.5d: optimistic lock for portal crew-record edits (docs/schema.sql). Adds a column with a constant default: no
-- table rewrite, existing rows read version 1. RLS, policy and grants on crew are unchanged.

-- +goose Up
ALTER TABLE crew ADD COLUMN version integer NOT NULL DEFAULT 1;

-- +goose Down
ALTER TABLE crew DROP COLUMN version;
