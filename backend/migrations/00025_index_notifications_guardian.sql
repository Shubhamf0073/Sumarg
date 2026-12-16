-- M5.1a: the parent app's push history (GET /parent/notifications, docs/04) pages one guardian's rows newest first;
-- no index led with guardian_id. No school is live yet: a plain CREATE INDEX holds its SHARE lock only briefly.
-- RLS, policies and grants unchanged.

-- +goose Up
CREATE INDEX notifications_guardian ON notifications (tenant_id, guardian_id, id) WHERE guardian_id IS NOT NULL;

-- +goose Down
DROP INDEX notifications_guardian;
