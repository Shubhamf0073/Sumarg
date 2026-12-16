-- M4.3b: the worker's minute check (late_start, unit_offline) finds every school's scheduled trips of today in one
-- statement; trips_today leads with tenant_id, so this partial index serves the cross-school scan. trips is small
-- (no school is live yet): a plain CREATE INDEX holds its SHARE lock only briefly. RLS, policies and grants unchanged.

-- +goose Up
CREATE INDEX trips_scheduled_day ON trips (service_date) WHERE status = 'scheduled';

-- +goose Down
DROP INDEX trips_scheduled_day;
