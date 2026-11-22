-- School portal: Routes + stops editor (docs/04 "School portal", docs/05 §14). RLS limits every query to the session's
-- school; the scope parameter is the campus-scoped user's own campus (null = all campuses), never a tenant filter.
-- Stops are never deleted (sf_app has no DELETE; boardings, trip_stops and students reference them): a removed stop
-- is deactivated and parked at seq 100+ so the active ones stay 1..n (UNIQUE (route_id, seq) is not deferrable).

-- name: ListRoutes :many
-- Routes list, paged by id (limit+1), with the number of active stops.
SELECT r.id, r.campus_id, r.code, r.name, r.direction, r.shift, r.vehicle_id, r.driver_crew_id,
       r.attendant_crew_id, r.planned_start, r.distance_m, (r.polyline IS NOT NULL)::boolean AS has_path,
       r.is_active, r.version, r.created_at,
       (SELECT count(*) FROM stops s WHERE s.route_id = r.id AND s.is_active)::int AS stop_count
FROM routes r
WHERE r.id > @after::bigint
  AND (sqlc.narg(scope)::bigint IS NULL OR r.campus_id = sqlc.narg(scope)::bigint)
ORDER BY r.id
LIMIT @lim::int;

-- name: GetRoute :one
-- Route detail / edit form / stops editor. No row = not this school's, or out of the user's scope (→ 404).
SELECT r.id, r.campus_id, r.code, r.name, r.direction, r.shift, r.vehicle_id, r.driver_crew_id,
       r.attendant_crew_id, r.planned_start, r.distance_m, (r.polyline IS NOT NULL)::boolean AS has_path,
       r.is_active, r.version, r.created_at,
       (SELECT count(*) FROM stops s WHERE s.route_id = r.id AND s.is_active)::int AS stop_count,
       r.polyline, c.lat AS campus_lat, c.lon AS campus_lon
FROM routes r
JOIN campuses c ON c.tenant_id = r.tenant_id AND c.id = r.campus_id
WHERE r.id = @id
  AND (sqlc.narg(scope)::bigint IS NULL OR r.campus_id = sqlc.narg(scope)::bigint);

-- name: CreateRoute :one
-- Add route. A taken code + direction + shift → unique violation (409 duplicate).
INSERT INTO routes (tenant_id, campus_id, code, name, direction, shift, vehicle_id, driver_crew_id,
                    attendant_crew_id, planned_start, is_active)
VALUES (app_tenant(), @campus_id, @code, @name, @direction, @shift, sqlc.narg(vehicle_id), sqlc.narg(driver_crew_id),
        sqlc.narg(attendant_crew_id), @planned_start, @is_active)
RETURNING id;

-- name: UpdateRoute :one
-- Edit route, conditional on the version the form was loaded with. No row = gone or changed meanwhile. A new campus
-- or direction makes the stored path wrong: it is cleared and recomputed on the next stops save.
UPDATE routes
SET campus_id = @campus_id, code = @code, name = @name, direction = @direction, shift = @shift,
    vehicle_id = sqlc.narg(vehicle_id), driver_crew_id = sqlc.narg(driver_crew_id),
    attendant_crew_id = sqlc.narg(attendant_crew_id), planned_start = @planned_start, is_active = @is_active,
    polyline = CASE WHEN campus_id = @campus_id AND direction = @direction THEN polyline END,
    distance_m = CASE WHEN campus_id = @campus_id AND direction = @direction THEN distance_m END,
    version = version + 1
WHERE id = @id AND version = @version
RETURNING id;

-- name: LockRouteVehicle :one
-- Assign a vehicle to a route: FOR SHARE so a racing vehicle edit serialises with the assignment. No row = not this
-- school's or out of the user's scope (→ 404).
SELECT campus_id, status
FROM vehicles
WHERE id = @id
  AND (sqlc.narg(scope)::bigint IS NULL OR campus_id = sqlc.narg(scope)::bigint)
FOR SHARE;

-- name: LockRouteCrew :one
-- Assign a driver/attendant to a route: the record and its user, FOR SHARE (role/status changes serialise with the
-- assignment). A crew user with no campus serves every campus. No row = not this school's or out of scope (→ 404).
SELECT c.kind, c.status, u.campus_id, u.is_active AS user_active
FROM crew c
JOIN users u ON u.tenant_id = c.tenant_id AND u.id = c.user_id
WHERE c.id = @id
  AND (sqlc.narg(scope)::bigint IS NULL OR u.campus_id IS NULL OR u.campus_id = sqlc.narg(scope)::bigint)
FOR SHARE OF c, u;

-- name: ListRouteStops :many
-- Stops editor / stops save: the route's active stops in order.
SELECT id, seq, name, lat, lon, radius_m, planned_offset_s
FROM stops
WHERE route_id = @route_id AND is_active
ORDER BY seq;

-- name: SaveRouteStopsHead :one
-- Stops save: bump the route's version (conditional, so it is the row lock that serialises two editors) and store
-- the path. keep_path = the stops' positions didn't change: the stored path stays.
UPDATE routes
SET polyline   = CASE WHEN @keep_path::boolean THEN polyline ELSE sqlc.narg(polyline)::text END,
    distance_m = CASE WHEN @keep_path::boolean THEN distance_m ELSE sqlc.narg(distance_m)::int END,
    version = version + 1
WHERE id = @id AND version = @version
RETURNING version;

-- name: StopsInUse :one
-- Stops save: removing a stop is refused while an active student is still assigned to it (409 stop_in_use).
SELECT EXISTS (SELECT 1 FROM students
               WHERE status = 'active'
                 AND (to_stop_id = ANY (@ids::bigint[]) OR from_stop_id = ANY (@ids::bigint[])))::boolean AS in_use;

-- name: RouteInUse :one
-- Edit route: moving it to another campus, flipping its direction or switching it off is refused while an active
-- student rides it either way (409 route_in_use). Run after the route row is locked; a student assignment holds it
-- FOR SHARE, so it either committed before this reads or waits and then sees the new values.
SELECT EXISTS (SELECT 1 FROM students
               WHERE status = 'active' AND transport
                 AND (to_route_id = @id::bigint OR from_route_id = @id::bigint))::boolean AS in_use;

-- name: ParkRouteStops :exec
-- Stops save, step 1: move every stop of the route to seq 20000+ so the final numbering can't collide midway.
-- (seq is smallint: this holds while a route has < 12 700 stops ever, inactive included — years of edits.)
UPDATE stops s
SET seq = 20000 + o.rn
FROM (SELECT p.id, row_number() OVER (ORDER BY p.seq) AS rn FROM stops p WHERE p.route_id = @route_id) o
WHERE s.id = o.id;

-- name: RetireRouteStops :exec
-- Stops save, step 2: deactivate the removed stops and number every inactive stop 100+ (active stops are ≤ 25).
UPDATE stops s
SET is_active = false, seq = 100 + o.rn
FROM (SELECT p.id, row_number() OVER (ORDER BY p.seq) AS rn
      FROM stops p
      WHERE p.route_id = @route_id AND (NOT p.is_active OR p.id = ANY (@removed::bigint[]))) o
WHERE s.id = o.id;

-- name: UpdateRouteStops :exec
-- Stops save, step 3: the kept stops, at their new place and values.
UPDATE stops s
SET seq = v.seq, name = v.name, lat = v.lat, lon = v.lon, radius_m = v.radius_m, planned_offset_s = v.offset_s
FROM (SELECT unnest(@ids::bigint[]) AS id, unnest(@seqs::smallint[]) AS seq, unnest(@names::text[]) AS name,
             unnest(@lats::float8[]) AS lat, unnest(@lons::float8[]) AS lon,
             unnest(@radii::smallint[]) AS radius_m, unnest(@offsets::int[]) AS offset_s) v
WHERE s.id = v.id AND s.route_id = @route_id;

-- name: InsertRouteStops :exec
-- Stops save, step 4: the new stops.
INSERT INTO stops (tenant_id, route_id, seq, name, lat, lon, radius_m, planned_offset_s)
SELECT app_tenant(), @route_id, v.seq, v.name, v.lat, v.lon, v.radius_m, v.offset_s
FROM (SELECT unnest(@seqs::smallint[]) AS seq, unnest(@names::text[]) AS name,
             unnest(@lats::float8[]) AS lat, unnest(@lons::float8[]) AS lon,
             unnest(@radii::smallint[]) AS radius_m, unnest(@offsets::int[]) AS offset_s) v;
