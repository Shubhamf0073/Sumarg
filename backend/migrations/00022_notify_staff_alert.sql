-- M4.3a: a critical/high alert queues an 'alert' push for the school's owner/admin/transport managers (user_id
-- recipients; docs/05 §4, docs/schema.sql). The CHECK only widens, so no existing row can fail it. Dropping and
-- re-adding it holds ACCESS EXCLUSIVE on notifications for one short scan of a small outbox (no school is live yet).
-- RLS, policies and grants unchanged.

-- +goose Up
ALTER TABLE notifications DROP CONSTRAINT notifications_event_check;
ALTER TABLE notifications ADD CONSTRAINT notifications_event_check CHECK (event IN ('boarded','alighted',
    'approaching','delay','trip_started','arrived_school','sos','absence_ack','announcement','not_boarded','otp',
    'invite','trip_cancelled','alert'));

-- +goose Down
DELETE FROM notifications WHERE event = 'alert';
ALTER TABLE notifications DROP CONSTRAINT notifications_event_check;
ALTER TABLE notifications ADD CONSTRAINT notifications_event_check CHECK (event IN ('boarded','alighted',
    'approaching','delay','trip_started','arrived_school','sos','absence_ack','announcement','not_boarded','otp',
    'invite','trip_cancelled'));
