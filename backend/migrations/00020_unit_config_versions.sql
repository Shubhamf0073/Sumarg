-- M3.5 config publisher: ingest builds each allocated/installed unit's config.v1 and keeps its cfgVer in bus_units, so
-- a restart republishes the same cfgVer when nothing changed and a change always moves it up (cfg_hash = SHA-256 of
-- the config without cfgVer). Platform columns: the sf_app column grant on bus_units does not list them.
-- unit_commands gets the index for its open commands (the table is empty: no units shipped).

-- +goose Up
ALTER TABLE bus_units ADD COLUMN cfg_ver integer NOT NULL DEFAULT 0,
    ADD COLUMN cfg_hash bytea;
CREATE INDEX unit_commands_open ON unit_commands (unit_id, id) WHERE status IN ('queued','sent');

-- +goose Down
DROP INDEX unit_commands_open;
ALTER TABLE bus_units DROP COLUMN cfg_hash, DROP COLUMN cfg_ver;
