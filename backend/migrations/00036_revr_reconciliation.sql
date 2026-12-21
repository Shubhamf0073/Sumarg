-- M8R.4: Rev R reconciliation (docs/05 §3). Boardings made from door events and cabin scans (method door / scan;
-- flagged = got off judged from two absent scans); unit_events results for a door event waiting for its scan
-- (pending), one a scan withdrew (withdrawn) and a processed scan (scan); scan_cards = the scan's full card set.
-- Expand only: old code never writes the new values and ignores the new columns.

-- +goose NO TRANSACTION

-- +goose Up
-- NO TRANSACTION: each statement commits on its own, so the long VALIDATE scans hold only SHARE UPDATE EXCLUSIVE
-- (ingest and the apps keep writing). Each widened CHECK is added under a new name NOT VALID, validated, then the
-- old one is dropped and the new one takes its name: the table is never without a check. The ACCESS EXCLUSIVE steps
-- are metadata only (a nullable / constant-default column, a NOT VALID check, a drop, a rename) and give up after
-- 5 s rather than queue behind a long transaction. Retry-safe: IF [NOT] EXISTS throughout.
SET lock_timeout = '5s';
ALTER TABLE boardings ADD COLUMN IF NOT EXISTS flagged boolean NOT NULL DEFAULT false;
ALTER TABLE boardings DROP CONSTRAINT IF EXISTS boardings_method_check_m8r4;
ALTER TABLE boardings ADD CONSTRAINT boardings_method_check_m8r4
    CHECK (method IN ('rfid','manual','door','scan')) NOT VALID;
ALTER TABLE unit_events ADD COLUMN IF NOT EXISTS scan_cards text[];
ALTER TABLE unit_events DROP CONSTRAINT IF EXISTS unit_events_result_check_m8r4;
ALTER TABLE unit_events ADD CONSTRAINT unit_events_result_check_m8r4
    CHECK (result IN ('board','alight','duplicate','unknown_card','no_trip','alert','trip_start','trip_end',
                      'ignored','pending','withdrawn','scan')) NOT VALID;
RESET lock_timeout;
ALTER TABLE boardings VALIDATE CONSTRAINT boardings_method_check_m8r4;
ALTER TABLE unit_events VALIDATE CONSTRAINT unit_events_result_check_m8r4;
SET lock_timeout = '5s';
ALTER TABLE boardings DROP CONSTRAINT IF EXISTS boardings_method_check;
ALTER TABLE boardings RENAME CONSTRAINT boardings_method_check_m8r4 TO boardings_method_check;
ALTER TABLE unit_events DROP CONSTRAINT IF EXISTS unit_events_result_check;
ALTER TABLE unit_events RENAME CONSTRAINT unit_events_result_check_m8r4 TO unit_events_result_check;
RESET lock_timeout;

-- +goose Down
-- Fails while a Rev R boarding or result exists (local/dev only).
ALTER TABLE unit_events DROP CONSTRAINT unit_events_result_check;
ALTER TABLE unit_events ADD CONSTRAINT unit_events_result_check
    CHECK (result IN ('board','alight','duplicate','unknown_card','no_trip','alert','trip_start','trip_end',
                      'ignored'));
ALTER TABLE unit_events DROP COLUMN scan_cards;
ALTER TABLE boardings DROP CONSTRAINT boardings_method_check;
ALTER TABLE boardings ADD CONSTRAINT boardings_method_check CHECK (method IN ('rfid','manual'));
ALTER TABLE boardings DROP COLUMN flagged;
