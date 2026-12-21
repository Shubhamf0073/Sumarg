-- M8R.11c (human decision 2026-12-21): schools whose photo_on_tap was kept true by 00032 are reset to off, so
-- turning BOARDING_PHOTOS_ENABLED on later shows no photo links until a school is switched on again from its /admin
-- page (M8R.11b). Each reset school gets a platform_audit_log row, like a change made on that page.

-- +goose Up
WITH reset AS (
    UPDATE tenant_settings SET photo_on_tap = false, updated_at = now()
    WHERE photo_on_tap
    RETURNING tenant_id, live_location
)
INSERT INTO platform_audit_log (actor_name, action, tenant_id, entity, entity_id, summary, changes)
SELECT 'migration 00033', 'school.switches_changed', tenant_id, 'tenant', tenant_id,
       'Parent features: boarding photos reset to off (M8R.11c)',
       jsonb_build_object('before', jsonb_build_object('live_location', live_location, 'photo_on_tap', true),
                          'after',  jsonb_build_object('live_location', live_location, 'photo_on_tap', false))
FROM reset;

-- +goose Down
-- Nothing: which schools had photos on is kept only in platform_audit_log (actor 'migration 00033').
SELECT 1;
