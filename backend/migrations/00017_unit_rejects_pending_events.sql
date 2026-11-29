-- M3.3: protocol v1 now accepts TAP, SOS, SOS_CLEAR, TRIP_START and TRIP_END events, but ingest stores events only
-- from M3.4. Until then a valid batch holding one is parked whole in unit_rejects (reason 'pending_events') and
-- acknowledged, so the unit's journal moves on and nothing is lost (invariant 5); M3.4 replays these rows.
-- unit_rejects is small (no units shipped): re-adding the CHECK scans it once under a brief ACCESS EXCLUSIVE lock.
-- RLS (none: platform-only), grants unchanged.

-- +goose Up
ALTER TABLE unit_rejects DROP CONSTRAINT unit_rejects_reason_check,
    ADD CONSTRAINT unit_rejects_reason_check CHECK (reason IN ('invalid','did_mismatch','too_big','pending_events'));

-- +goose Down
-- Refuses to run while parked batches exist: replay them (M3.4) rather than delete them.
ALTER TABLE unit_rejects DROP CONSTRAINT unit_rejects_reason_check,
    ADD CONSTRAINT unit_rejects_reason_check CHECK (reason IN ('invalid','did_mismatch','too_big'));
