-- M8R.4a: a cabin scan reads its bus's pending door "got off" events (ingest PendingDoors) through this partial
-- index instead of the bus's day of unit_events. Few rows match: a door event is pending only until the next scan.

-- +goose NO TRANSACTION

-- +goose Up
CREATE INDEX CONCURRENTLY IF NOT EXISTS unit_events_door_pending ON unit_events (tenant_id, vehicle_id, at)
    WHERE kind = 'DOOR' AND result = 'pending';

-- +goose Down
DROP INDEX CONCURRENTLY IF EXISTS unit_events_door_pending;
