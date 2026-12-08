-- M4.2a trip start/end: who ended a trip, the staff override of a failed inspection, at most one running trip per
-- bus (a new start ends the running one first), unit_events results for TRIP_START/TRIP_END, the index the no_trip
-- re-check reads, and one TRIP_START/TRIP_END command per unit and trip. Tables are small (no shipped units; trips
-- per school per day), so plain DDL in one transaction.

-- +goose Up
ALTER TABLE trips
    ADD COLUMN ended_by text CHECK (ended_by IN ('driver_app','unit','auto','admin')),
    ADD COLUMN inspection_override_by bigint,
    ADD COLUMN inspection_override_at timestamptz,
    ADD COLUMN inspection_override_reason text,
    ADD FOREIGN KEY (tenant_id, inspection_override_by) REFERENCES users (tenant_id, id);
-- A bus runs one trip at a time: should a bus hold more than one started trip (nothing started trips before M4.2 but
-- fixtures), the older ones are completed now, as a new start does (docs/05 §1).
UPDATE trips t SET status = 'completed', ended_at = now(), ended_by = 'auto', version = t.version + 1
WHERE t.status = 'started'
  AND EXISTS (SELECT 1 FROM trips n
              WHERE n.tenant_id = t.tenant_id AND n.vehicle_id = t.vehicle_id AND n.status = 'started'
                AND (coalesce(n.started_at, '-infinity'), n.id) > (coalesce(t.started_at, '-infinity'), t.id));
CREATE UNIQUE INDEX trips_one_running ON trips (tenant_id, vehicle_id) WHERE status = 'started';
CREATE INDEX trips_ended ON trips (ended_at) WHERE ended_at IS NOT NULL;

ALTER TABLE unit_events DROP CONSTRAINT unit_events_result_check;
ALTER TABLE unit_events ADD CONSTRAINT unit_events_result_check
    CHECK (result IN ('board','alight','duplicate','unknown_card','no_trip','alert','trip_start','trip_end','ignored'));
CREATE INDEX unit_events_no_trip ON unit_events (at) WHERE result = 'no_trip' AND kind = 'TAP';

CREATE UNIQUE INDEX unit_commands_trip ON unit_commands (unit_id, (cmd->>'type'), (cmd->'p'->>'trip'))
    WHERE cmd->>'type' IN ('TRIP_START','TRIP_END');

-- +goose Down
DROP INDEX unit_commands_trip;
DROP INDEX unit_events_no_trip;
UPDATE unit_events SET result = NULL WHERE result IN ('trip_start','trip_end','ignored');
ALTER TABLE unit_events DROP CONSTRAINT unit_events_result_check;
ALTER TABLE unit_events ADD CONSTRAINT unit_events_result_check
    CHECK (result IN ('board','alight','duplicate','unknown_card','no_trip','alert'));
DROP INDEX trips_ended;
DROP INDEX trips_one_running;
ALTER TABLE trips DROP COLUMN inspection_override_reason, DROP COLUMN inspection_override_at,
    DROP COLUMN inspection_override_by, DROP COLUMN ended_by;
