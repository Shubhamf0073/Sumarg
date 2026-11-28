-- M2.6a: a cancelled trip queues a 'trip_cancelled' push for the riders' guardians (docs/05 §6, docs/schema.sql).
-- The CHECK only widens, so no existing row can fail it. Dropping and re-adding it holds ACCESS EXCLUSIVE on
-- notifications for one short scan of a small outbox (no school is live yet). RLS, policies and grants unchanged.

-- +goose Up
ALTER TABLE notifications DROP CONSTRAINT notifications_event_check;
ALTER TABLE notifications ADD CONSTRAINT notifications_event_check CHECK (event IN ('boarded','alighted',
    'approaching','delay','trip_started','arrived_school','sos','absence_ack','announcement','not_boarded','otp',
    'invite','trip_cancelled'));

-- +goose Down
DELETE FROM notifications WHERE event = 'trip_cancelled';
ALTER TABLE notifications DROP CONSTRAINT notifications_event_check;
ALTER TABLE notifications ADD CONSTRAINT notifications_event_check CHECK (event IN ('boarded','alighted',
    'approaching','delay','trip_started','arrived_school','sos','absence_ack','announcement','not_boarded','otp',
    'invite'));
