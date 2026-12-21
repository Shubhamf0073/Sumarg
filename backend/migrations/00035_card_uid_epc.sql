-- M8R.5: rfid_cards.uid takes exactly the card ids a unit accepts (protocol.CardIDPattern, docs/13 §3): a UHF EPC of
-- 96/128 bits (24/32 hex) or a 13.56 MHz UID of 4/7/10 bytes (8/14/20 hex, still valid: docs/09 V26). The old CHECK
-- allowed any length 8–20, which the roster builder would skip silently; no writer ever produced one (portal, demo
-- and simulator seeds use the exact lengths), and the guard below stops the migration if a row has one anyway.
-- One tx, a brief ACCESS EXCLUSIVE lock while the small table is rechecked.

-- +goose Up
LOCK TABLE rfid_cards IN ACCESS EXCLUSIVE MODE;   -- no card slips in between the guard and the new CHECK
-- +goose StatementBegin
DO $$
DECLARE n bigint;
BEGIN
    SELECT count(*) INTO n FROM rfid_cards WHERE length(uid) NOT IN (8, 14, 20);
    IF n > 0 THEN
        RAISE EXCEPTION 'rfid_cards: % row(s) with a uid length a unit never accepts; revoke and fix them first', n;
    END IF;
END $$;
-- +goose StatementEnd
ALTER TABLE rfid_cards DROP CONSTRAINT rfid_cards_uid_check;
ALTER TABLE rfid_cards ADD CONSTRAINT rfid_cards_uid_check
    CHECK (uid ~ '^([0-9A-F]{8}|[0-9A-F]{14}|[0-9A-F]{20}|[0-9A-F]{24}|[0-9A-F]{32})$');

-- +goose Down
-- Fails while an EPC card row exists (local/dev only).
ALTER TABLE rfid_cards DROP CONSTRAINT rfid_cards_uid_check;
ALTER TABLE rfid_cards ADD CONSTRAINT rfid_cards_uid_check CHECK (uid ~ '^[0-9A-F]{8,20}$');
