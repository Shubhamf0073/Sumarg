-- Worker: the daily trip job (docs/05 §1). Platform pool (BYPASSRLS): every query names its school.

-- name: TripPlanSchools :many
-- Daily trips: the schools to plan for — every one that isn't cancelled (a suspended school's units keep logging),
-- has settings and has an active regular route (with or without a vehicle: those without are logged).
SELECT t.id FROM tenants t
JOIN tenant_settings s ON s.tenant_id = t.id
WHERE t.status <> 'cancelled'
  AND EXISTS (SELECT 1 FROM routes r WHERE r.tenant_id = t.id AND r.is_active AND r.shift = 'regular')
ORDER BY t.id;

-- name: LockSchoolSettings :one
-- Daily trips, one school: holds its settings row FOR SHARE, so a holiday added for today waits for the job (and
-- then cancels what it made) or commits first. Its own statement: the school-day check after it needs a snapshot
-- taken once the lock is held (a waiting FOR SHARE keeps its statement's older snapshot for subqueries). No row =
-- no settings → no trips.
SELECT tenant_id FROM tenant_settings WHERE tenant_id = @tenant_id::bigint FOR SHARE;

-- name: IsSchoolDay :one
-- Daily trips, one school, after LockSchoolSettings: the date is one of its weekdays and not a holiday.
SELECT (extract(isodow FROM @service_date::date)::smallint = ANY (s.school_days)
        AND NOT EXISTS (SELECT 1 FROM holidays h
                        WHERE h.tenant_id = s.tenant_id AND h.on_date = @service_date::date
                          AND h.deleted_at IS NULL))::boolean AS school_day
FROM tenant_settings s
WHERE s.tenant_id = @tenant_id::bigint;

-- name: CreateDayTrips :execrows
-- Daily trips, one school: one scheduled trip per active regular route with a vehicle on an active campus, taking
-- the route's vehicle and crew and the unit installed on that vehicle. A trip already there (even cancelled) stays.
INSERT INTO trips (tenant_id, route_id, service_date, vehicle_id, unit_id, driver_crew_id, attendant_crew_id)
SELECT r.tenant_id, r.id, @service_date::date, r.vehicle_id, u.id, r.driver_crew_id, r.attendant_crew_id
FROM routes r
JOIN campuses c ON c.tenant_id = r.tenant_id AND c.id = r.campus_id AND c.is_active
LEFT JOIN bus_units u ON u.tenant_id = r.tenant_id AND u.vehicle_id = r.vehicle_id AND u.status = 'installed'
WHERE r.tenant_id = @tenant_id::bigint AND r.is_active AND r.shift = 'regular' AND r.vehicle_id IS NOT NULL
ORDER BY r.id
ON CONFLICT (tenant_id, route_id, service_date) DO NOTHING;

-- name: CountRoutesWithoutVehicle :one
-- Daily trips, one school: active regular routes skipped for having no vehicle (logged as a warning).
SELECT count(*)::int FROM routes
WHERE tenant_id = @tenant_id::bigint AND is_active AND shift = 'regular' AND vehicle_id IS NULL;
