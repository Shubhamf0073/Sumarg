-- School portal: Settings → Users (docs/04 "School portal", docs/05 §2). RLS limits every query to the session's
-- school; the scope parameter is the campus-scoped user's own campus (null = all campuses), never a tenant filter.
-- Secrets (password_hash, pin_hash) are never selected here.

-- name: ListUsers :many
-- Users list, paged by id (limit+1). A campus-scoped admin sees only users on their campus.
SELECT id, campus_id, name, mobile, email, role, must_change_secret, is_active, version, created_at
FROM users
WHERE id > @after::bigint
  AND (sqlc.narg(scope)::bigint IS NULL OR campus_id = sqlc.narg(scope)::bigint)
ORDER BY id
LIMIT @lim::int;

-- name: GetUser :one
-- User detail / edit form. No row = not this school's, or out of the user's scope (→ 404).
SELECT id, campus_id, name, mobile, email, role, must_change_secret, is_active, version, created_at
FROM users
WHERE id = @id
  AND (sqlc.narg(scope)::bigint IS NULL OR campus_id = sqlc.narg(scope)::bigint);

-- name: CreateUser :one
-- Add user: portal roles get the unusable password hash, crew the PIN hash (users_secret check).
INSERT INTO users (tenant_id, campus_id, name, mobile, email, role, password_hash, pin_hash, must_change_secret)
VALUES (app_tenant(), sqlc.narg(campus_id), @name, @mobile, sqlc.narg(email), @role, sqlc.narg(password_hash),
        sqlc.narg(pin_hash), true)
RETURNING id;

-- name: UpdateUser :one
-- Edit user, conditional on the version the form was loaded with. No row = gone or changed meanwhile.
UPDATE users
SET campus_id = sqlc.narg(campus_id), name = @name, mobile = @mobile, email = sqlc.narg(email), role = @role,
    is_active = @is_active, version = version + 1
WHERE id = @id AND version = @version
RETURNING id;

-- name: LockActiveOwners :many
-- Before demoting or deactivating an owner: the school's active owners, locked, so two owners demoting each other at
-- once serialise and the second sees the first's change (docs/05 §2 last owner).
SELECT id FROM users WHERE role = 'owner' AND is_active ORDER BY id FOR UPDATE;

-- name: ResetUserPassword :exec
-- Reactivate a portal user: the old password is dropped for an unusable one until the new link is used.
UPDATE users SET password_hash = @password_hash, must_change_secret = true, failed_logins = 0,
                 fail_window_start = NULL, fail_window_count = 0, version = version + 1
WHERE id = @id;

-- name: SetUserPIN :exec
-- New crew user's PIN reset / reactivation: a fresh PIN the user must change; failures cleared.
UPDATE users SET pin_hash = @pin_hash, must_change_secret = true, failed_logins = 0, fail_window_start = NULL,
                 fail_window_count = 0, version = version + 1
WHERE id = @id;

-- name: EndUserSessions :execrows
-- Deactivate user / PIN reset: every live session of the user ends, same transaction.
UPDATE sessions SET revoked_at = now() WHERE user_id = @user_id AND revoked_at IS NULL;

-- name: SpendUserLinks :execrows
-- Deactivate user / new link: the user's unused set-password links stop working.
UPDATE user_secret_links SET used_at = now() WHERE user_id = @user_id AND used_at IS NULL;

-- name: CreateUserLink :one
-- New portal user / "new password link" / reactivation: a one-time link for an active portal user. No row → the
-- user is crew or inactive.
INSERT INTO user_secret_links (tenant_id, user_id, token_hash, expires_at)
SELECT users.tenant_id, users.id, @token_hash::bytea, now() + make_interval(hours => @lifetime_hours::int)
FROM users
WHERE users.id = @user_id AND users.is_active AND users.role IN ('owner','admin','transport_manager')
RETURNING expires_at;
