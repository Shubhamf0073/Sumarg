-- M6.1: a parent request approved or rejected in the portal queues a 'request_update' push to the child's guardians
-- (docs/05 §8, docs/schema.sql). The CHECK only widens, so no existing row can fail it. Dropping and re-adding it
-- holds ACCESS EXCLUSIVE on notifications for one short scan of a small outbox (no school is live yet).
-- RLS, policies and grants unchanged.

-- +goose Up
ALTER TABLE notifications DROP CONSTRAINT notifications_event_check;
ALTER TABLE notifications ADD CONSTRAINT notifications_event_check CHECK (event IN ('boarded','alighted',
    'approaching','delay','trip_started','arrived_school','sos','absence_ack','announcement','not_boarded','otp',
    'invite','trip_cancelled','alert','request_update'));

-- +goose Down
DELETE FROM notifications WHERE event = 'request_update';
ALTER TABLE notifications DROP CONSTRAINT notifications_event_check;
ALTER TABLE notifications ADD CONSTRAINT notifications_event_check CHECK (event IN ('boarded','alighted',
    'approaching','delay','trip_started','arrived_school','sos','absence_ack','announcement','not_boarded','otp',
    'invite','trip_cancelled','alert'));
