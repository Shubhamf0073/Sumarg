-- M8R.11: a per-school live-location switch (with config LIVE_LOCATION_ENABLED, docs/05 §3), and new schools take
-- no tap photos unless asked (Rev R has no camera, docs/02 A33). Existing rows keep their photo_on_tap.

-- +goose Up
ALTER TABLE tenant_settings ADD COLUMN live_location boolean NOT NULL DEFAULT false;
ALTER TABLE tenant_settings ALTER COLUMN photo_on_tap SET DEFAULT false;

-- +goose Down
ALTER TABLE tenant_settings ALTER COLUMN photo_on_tap SET DEFAULT true;
ALTER TABLE tenant_settings DROP COLUMN live_location;
