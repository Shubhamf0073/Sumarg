-- M8R.27 (docs/02 A36): owners, admins and transport managers sign in to the app with their portal password.
-- Their install-bound sessions are client 'staff_app'. Widening the CHECK: every existing row already passes, so it
-- is added NOT VALID (a brief lock, no scan) and then validated, which scans the table without blocking writes.

-- +goose Up
ALTER TABLE sessions DROP CONSTRAINT sessions_client_check;
ALTER TABLE sessions ADD CONSTRAINT sessions_client_check
    CHECK (client IN ('web','driver_app','parent_app','staff_app')) NOT VALID;
ALTER TABLE sessions VALIDATE CONSTRAINT sessions_client_check;

-- +goose Down
-- Local/dev only (production never runs Down, docs/06 §8): staff app sessions and their push tokens are discarded,
-- the one place a hard delete is accepted, because the narrower CHECK can't hold them.
DELETE FROM push_tokens WHERE session_id IN (SELECT id FROM sessions WHERE client = 'staff_app');
DELETE FROM sessions WHERE client = 'staff_app';
ALTER TABLE sessions DROP CONSTRAINT sessions_client_check;
ALTER TABLE sessions ADD CONSTRAINT sessions_client_check CHECK (client IN ('web','driver_app','parent_app'));
