-- M1.5a: optimistic lock for portal campus edits (docs/schema.sql). Adds a column with a constant default: no table
-- rewrite, existing rows read version 1. RLS, policy and grants on campuses are unchanged.

-- +goose Up
ALTER TABLE campuses ADD COLUMN version integer NOT NULL DEFAULT 1;

-- +goose Down
ALTER TABLE campuses DROP COLUMN version;
