-- M3.4 security fix: a tap photo joins a school's files only once its TAP is in that school's unit_events (so it was
-- taken after the unit's allocation, docs/05 §13). A photo that comes first is held here, platform-side (no tenant,
-- no sf_app grant), and promoted when its TAP is stored; a photo of a previous school's tap never reaches the new one.
-- unit_rejects is small (no units shipped): the CHECK re-scans take a brief lock; the new column is nullable.

-- +goose Up
ALTER TABLE unit_rejects ADD COLUMN photo_seq bigint,
    DROP CONSTRAINT unit_rejects_channel_check,
    ADD CONSTRAINT unit_rejects_channel_check CHECK (channel IN ('telemetry','status','ack','photo')),
    DROP CONSTRAINT unit_rejects_reason_check,
    ADD CONSTRAINT unit_rejects_reason_check CHECK (reason IN ('invalid','did_mismatch','too_big','pending_events',
                                                               'before_allocation','pending_tap')),
    ADD CONSTRAINT unit_rejects_photo CHECK ((reason = 'pending_tap') = (photo_seq IS NOT NULL));
CREATE UNIQUE INDEX unit_rejects_pending_photo ON unit_rejects (unit_id, photo_seq) WHERE reason = 'pending_tap';

-- +goose Down
DROP INDEX unit_rejects_pending_photo;
ALTER TABLE unit_rejects DROP CONSTRAINT unit_rejects_photo,
    DROP CONSTRAINT unit_rejects_reason_check,
    ADD CONSTRAINT unit_rejects_reason_check CHECK (reason IN ('invalid','did_mismatch','too_big','pending_events',
                                                               'before_allocation')),
    DROP CONSTRAINT unit_rejects_channel_check,
    ADD CONSTRAINT unit_rejects_channel_check CHECK (channel IN ('telemetry','status','ack')),
    DROP COLUMN photo_seq;
