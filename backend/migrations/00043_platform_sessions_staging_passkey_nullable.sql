-- M12.0: Allow NULL passkey_id on platform_sessions for staging zero-2FA direct admin login (docs/02 A46).
-- GetPlatformSession refuses NULL passkey_id sessions unless APP_ENV=staging, STAGING_DISABLE_2FA=true,
-- and zero non-demo tenants exist.

-- +goose Up
ALTER TABLE platform_sessions
    ALTER COLUMN passkey_id DROP NOT NULL;

-- +goose Down
DELETE FROM platform_sessions WHERE passkey_id IS NULL;
ALTER TABLE platform_sessions
    ALTER COLUMN passkey_id SET NOT NULL;
