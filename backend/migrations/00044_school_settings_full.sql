-- +goose Up
-- M12.1: Full school settings (FR-013, docs/16 §8): extra notification toggles, maintenance defaults, and
-- optimistic-lock version on tenant_settings. Forced RLS and sf_app grants (no DELETE) stay unchanged.
SET lock_timeout = '5s';

ALTER TABLE tenant_settings
    ADD COLUMN notify_trip_started boolean NOT NULL DEFAULT true,
    ADD COLUMN notify_arrived_school boolean NOT NULL DEFAULT true,
    ADD COLUMN notify_delay boolean NOT NULL DEFAULT true,
    ADD COLUMN work_order_approval_paise bigint NOT NULL DEFAULT 500000
        CHECK (work_order_approval_paise >= 0),
    ADD COLUMN default_service_interval_days integer NOT NULL DEFAULT 90
        CHECK (default_service_interval_days BETWEEN 7 AND 730),
    ADD COLUMN default_service_interval_km integer NOT NULL DEFAULT 5000
        CHECK (default_service_interval_km BETWEEN 500 AND 50000),
    ADD COLUMN version integer NOT NULL DEFAULT 1
        CHECK (version >= 1);

RESET lock_timeout;

-- +goose Down
SET lock_timeout = '5s';

ALTER TABLE tenant_settings
    DROP COLUMN IF EXISTS version,
    DROP COLUMN IF EXISTS default_service_interval_km,
    DROP COLUMN IF EXISTS default_service_interval_days,
    DROP COLUMN IF EXISTS work_order_approval_paise,
    DROP COLUMN IF EXISTS notify_delay,
    DROP COLUMN IF EXISTS notify_arrived_school,
    DROP COLUMN IF EXISTS notify_trip_started;

RESET lock_timeout;
