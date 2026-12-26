-- Driver / attendant app: phone GPS during a running trip (M8R.30, docs/02 A38, docs/04 "Driver / attendant app").
-- RLS limits every query to the session's school; the crew member is matched on crew.user_id = the session's user,
-- as driver or attendant. Used only for the M8R.29 campus-return trip-end check, never for live maps.

-- name: CrewPositionTrip :one
-- Phone position report: the trip, its campus geofence, and my crew id, only if I am its driver or attendant (no row → 404).
SELECT t.id, t.status, t.started_at, cr.id AS crew_id,
       c.lat AS campus_lat, c.lon AS campus_lon, c.geofence_m AS campus_geofence_m
FROM trips t
JOIN routes r ON r.tenant_id = t.tenant_id AND r.id = t.route_id
JOIN campuses c ON c.tenant_id = r.tenant_id AND c.id = r.campus_id
JOIN crew cr ON cr.tenant_id = t.tenant_id AND cr.user_id = @user_id::bigint
            AND cr.id IN (t.driver_crew_id, t.attendant_crew_id)
WHERE t.id = @id::bigint;

-- name: InsertTripCrewPositions :execrows
-- Phone position report: stores a batch of validated fixes for the running trip (idempotent on trip, crew, at).
INSERT INTO trip_crew_positions (tenant_id, trip_id, crew_id, at, received_at, lat, lon, accuracy_m)
SELECT app_tenant(), @trip_id::bigint, @crew_id::bigint, f.at, @received_at::timestamptz, f.lat, f.lon, f.accuracy_m
FROM jsonb_to_recordset(@fixes::jsonb)
     AS f(at timestamptz, lat double precision, lon double precision, accuracy_m real)
ON CONFLICT (tenant_id, trip_id, crew_id, at) DO NOTHING;
