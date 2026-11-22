-- M2.3a: the invite SMS (POST /api/school/guardians/{id}/invite) is queued in the notifications outbox as event
-- 'invite' (docs/schema.sql). The CHECK only widens, so no existing row can fail it. Dropping and re-adding it holds
-- ACCESS EXCLUSIVE on notifications for one short scan of a small outbox (no school is live yet). RLS, policies and
-- grants are unchanged.

-- +goose Up
ALTER TABLE notifications DROP CONSTRAINT notifications_event_check;
ALTER TABLE notifications ADD CONSTRAINT notifications_event_check CHECK (event IN ('boarded','alighted',
    'approaching','delay','trip_started','arrived_school','sos','absence_ack','announcement','not_boarded','otp',
    'invite'));

-- +goose Down
DELETE FROM notifications WHERE event = 'invite';
ALTER TABLE notifications DROP CONSTRAINT notifications_event_check;
ALTER TABLE notifications ADD CONSTRAINT notifications_event_check CHECK (event IN ('boarded','alighted',
    'approaching','delay','trip_started','arrived_school','sos','absence_ack','announcement','not_boarded','otp'));
