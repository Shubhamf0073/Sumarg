-- M8R.32: Multi-institution metadata (human decision 2026-12-27, docs/02 A40, docs/09 V40).
-- Adds tenants.institution_kind ('school' | 'university' | 'trust', default 'school') and widens
-- tenants.board to include UGC, AICTE, state_university, and autonomous. Expand-only.

-- +goose NO TRANSACTION

-- +goose Up
SET lock_timeout = '5s';
ALTER TABLE tenants ADD COLUMN IF NOT EXISTS institution_kind text NOT NULL DEFAULT 'school'
    CONSTRAINT tenants_institution_kind_check CHECK (institution_kind IN ('school','university','trust'));
-- Widened CHECK goes in under a temporary name NOT VALID, is validated (SHARE UPDATE EXCLUSIVE only), then replaces
-- the old one: tenants is never without a check.
ALTER TABLE tenants DROP CONSTRAINT IF EXISTS tenants_board_check_m8r32;
ALTER TABLE tenants ADD CONSTRAINT tenants_board_check_m8r32
    CHECK (board IN ('CBSE','ICSE','GSEB','IB','IGCSE','UGC','AICTE','state_university','autonomous','other')) NOT VALID;
RESET lock_timeout;
ALTER TABLE tenants VALIDATE CONSTRAINT tenants_board_check_m8r32;
SET lock_timeout = '5s';
ALTER TABLE tenants DROP CONSTRAINT IF EXISTS tenants_board_check;
ALTER TABLE tenants RENAME CONSTRAINT tenants_board_check_m8r32 TO tenants_board_check;
RESET lock_timeout;

-- +goose Down
SET lock_timeout = '5s';
ALTER TABLE tenants DROP CONSTRAINT IF EXISTS tenants_board_check_m8r32;
ALTER TABLE tenants DROP CONSTRAINT IF EXISTS tenants_board_check;
ALTER TABLE tenants ADD CONSTRAINT tenants_board_check
    CHECK (board IN ('CBSE','ICSE','GSEB','IB','IGCSE','other'));
ALTER TABLE tenants DROP COLUMN IF EXISTS institution_kind;
RESET lock_timeout;
