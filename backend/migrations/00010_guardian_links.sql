-- M2.3: guardians and pickup permissions (docs/schema.sql). guardians.version is the portal edit lock;
-- student_guardians.is_active marks an unlinked guardian (sf_app has no DELETE). Both columns have constant
-- defaults: no table rewrite, existing rows read version 1 / active. The partial unique index keeps one primary
-- guardian per student; no school is live yet, so a plain (in-transaction) build is fine. RLS, policies and grants
-- are unchanged.

-- +goose Up
ALTER TABLE guardians ADD COLUMN version integer NOT NULL DEFAULT 1;
ALTER TABLE student_guardians ADD COLUMN is_active boolean NOT NULL DEFAULT true;
CREATE UNIQUE INDEX student_guardians_one_primary ON student_guardians (tenant_id, student_id)
    WHERE is_primary AND is_active;

-- +goose Down
DROP INDEX student_guardians_one_primary;
ALTER TABLE student_guardians DROP COLUMN is_active;
ALTER TABLE guardians DROP COLUMN version;
