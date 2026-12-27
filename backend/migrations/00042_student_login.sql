-- M8R.33: Student login (4th mobile role `student`, docs/02 A40, docs/08-plan.md).
-- Expand-only; no sf_app DELETE grants added.

-- +goose NO TRANSACTION

-- +goose Up
SET lock_timeout = '5s';

-- 1. tenant_settings: per-institution student login & self-absence switches (both default false).
ALTER TABLE tenant_settings
    ADD COLUMN IF NOT EXISTS student_login_enabled boolean NOT NULL DEFAULT false,
    ADD COLUMN IF NOT EXISTS student_self_absence boolean NOT NULL DEFAULT false;

-- 2. students: optional mobile, app_access, language (default 'en').
ALTER TABLE students
    ADD COLUMN IF NOT EXISTS mobile text,
    ADD COLUMN IF NOT EXISTS app_access boolean NOT NULL DEFAULT false,
    ADD COLUMN IF NOT EXISTS language text NOT NULL DEFAULT 'en';
ALTER TABLE students DROP CONSTRAINT IF EXISTS students_mobile_check;
ALTER TABLE students ADD CONSTRAINT students_mobile_check
    CHECK (mobile ~ '^[6-9][0-9]{9}$') NOT VALID;
ALTER TABLE students DROP CONSTRAINT IF EXISTS students_language_check;
ALTER TABLE students ADD CONSTRAINT students_language_check
    CHECK (language IN ('en','gu','hi')) NOT VALID;
ALTER TABLE students DROP CONSTRAINT IF EXISTS students_app_access_mobile;
ALTER TABLE students ADD CONSTRAINT students_app_access_mobile
    CHECK (NOT app_access OR mobile IS NOT NULL) NOT VALID;

-- 3. sessions: student_id, widened client & one-principal checks.
ALTER TABLE sessions ADD COLUMN IF NOT EXISTS student_id bigint;
ALTER TABLE sessions DROP CONSTRAINT IF EXISTS sessions_student_fk;
ALTER TABLE sessions ADD CONSTRAINT sessions_student_fk
    FOREIGN KEY (tenant_id, student_id) REFERENCES students (tenant_id, id) NOT VALID;
ALTER TABLE sessions DROP CONSTRAINT IF EXISTS sessions_client_check_m8r33;
ALTER TABLE sessions ADD CONSTRAINT sessions_client_check_m8r33
    CHECK (client IN ('web','driver_app','parent_app','staff_app','student_app')) NOT VALID;
ALTER TABLE sessions DROP CONSTRAINT IF EXISTS sessions_one_principal_m8r33;
ALTER TABLE sessions ADD CONSTRAINT sessions_one_principal_m8r33
    CHECK (num_nonnulls(user_id, guardian_id, student_id, platform_user_id) = 1) NOT VALID;

-- 4. otp_challenges: scope ('parent' | 'student'), otp_recent stays unscoped across both scopes.
ALTER TABLE otp_challenges ADD COLUMN IF NOT EXISTS scope text NOT NULL DEFAULT 'parent';
ALTER TABLE otp_challenges DROP CONSTRAINT IF EXISTS otp_challenges_scope_check;
ALTER TABLE otp_challenges ADD CONSTRAINT otp_challenges_scope_check
    CHECK (scope IN ('parent','student')) NOT VALID;

-- 5. absences: by_student marker, mutually exclusive with guardian_id.
ALTER TABLE absences ADD COLUMN IF NOT EXISTS by_student boolean NOT NULL DEFAULT false;
ALTER TABLE absences DROP CONSTRAINT IF EXISTS absences_actor;
ALTER TABLE absences ADD CONSTRAINT absences_actor
    CHECK (NOT (by_student AND guardian_id IS NOT NULL)) NOT VALID;

-- 6. notifications: student_id, widened one-recipient check.
ALTER TABLE notifications ADD COLUMN IF NOT EXISTS student_id bigint;
ALTER TABLE notifications DROP CONSTRAINT IF EXISTS notifications_student_fk;
ALTER TABLE notifications ADD CONSTRAINT notifications_student_fk
    FOREIGN KEY (tenant_id, student_id) REFERENCES students (tenant_id, id) NOT VALID;
ALTER TABLE notifications DROP CONSTRAINT IF EXISTS notifications_one_recipient_m8r33;
ALTER TABLE notifications ADD CONSTRAINT notifications_one_recipient_m8r33
    CHECK (num_nonnulls(guardian_id, user_id, student_id) = 1) NOT VALID;

-- 7. announcement_reads: allow either guardian_id or student_id.
ALTER TABLE announcement_reads ALTER COLUMN guardian_id DROP NOT NULL;
ALTER TABLE announcement_reads ADD COLUMN IF NOT EXISTS student_id bigint;
ALTER TABLE announcement_reads DROP CONSTRAINT IF EXISTS announcement_reads_student_fk;
ALTER TABLE announcement_reads ADD CONSTRAINT announcement_reads_student_fk
    FOREIGN KEY (tenant_id, student_id) REFERENCES students (tenant_id, id) NOT VALID;
ALTER TABLE announcement_reads DROP CONSTRAINT IF EXISTS announcement_reads_one_reader;
ALTER TABLE announcement_reads ADD CONSTRAINT announcement_reads_one_reader
    CHECK (num_nonnulls(guardian_id, student_id) = 1) NOT VALID;

-- 8. audit_log: student_id actor column.
ALTER TABLE audit_log ADD COLUMN IF NOT EXISTS student_id bigint;

RESET lock_timeout;

-- Validate constraints (SHARE UPDATE EXCLUSIVE only).
ALTER TABLE students VALIDATE CONSTRAINT students_mobile_check;
ALTER TABLE students VALIDATE CONSTRAINT students_language_check;
ALTER TABLE students VALIDATE CONSTRAINT students_app_access_mobile;
ALTER TABLE sessions VALIDATE CONSTRAINT sessions_student_fk;
ALTER TABLE sessions VALIDATE CONSTRAINT sessions_client_check_m8r33;
ALTER TABLE sessions VALIDATE CONSTRAINT sessions_one_principal_m8r33;
ALTER TABLE otp_challenges VALIDATE CONSTRAINT otp_challenges_scope_check;
ALTER TABLE absences VALIDATE CONSTRAINT absences_actor;
ALTER TABLE notifications VALIDATE CONSTRAINT notifications_student_fk;
ALTER TABLE notifications VALIDATE CONSTRAINT notifications_one_recipient_m8r33;
ALTER TABLE announcement_reads VALIDATE CONSTRAINT announcement_reads_student_fk;
ALTER TABLE announcement_reads VALIDATE CONSTRAINT announcement_reads_one_reader;

-- Swap widened CHECK constraints without ever leaving tables unchecked.
SET lock_timeout = '5s';
ALTER TABLE sessions DROP CONSTRAINT IF EXISTS sessions_client_check;
ALTER TABLE sessions RENAME CONSTRAINT sessions_client_check_m8r33 TO sessions_client_check;
ALTER TABLE sessions DROP CONSTRAINT IF EXISTS sessions_one_principal;
ALTER TABLE sessions RENAME CONSTRAINT sessions_one_principal_m8r33 TO sessions_one_principal;
ALTER TABLE notifications DROP CONSTRAINT IF EXISTS notifications_one_recipient;
ALTER TABLE notifications RENAME CONSTRAINT notifications_one_recipient_m8r33 TO notifications_one_recipient;
RESET lock_timeout;

-- Indexes (concurrently; no transaction).
CREATE UNIQUE INDEX CONCURRENTLY IF NOT EXISTS students_active_login_mobile
    ON students (tenant_id, mobile)
    WHERE mobile IS NOT NULL AND app_access = true AND status = 'active';
CREATE INDEX CONCURRENTLY IF NOT EXISTS sessions_student
    ON sessions (tenant_id, student_id)
    WHERE revoked_at IS NULL;
DROP INDEX CONCURRENTLY IF EXISTS otp_live;
CREATE INDEX CONCURRENTLY IF NOT EXISTS otp_live
    ON otp_challenges (tenant_id, scope, mobile, created_at DESC)
    WHERE consumed_at IS NULL;
CREATE INDEX CONCURRENTLY IF NOT EXISTS notifications_student
    ON notifications (tenant_id, student_id, id)
    WHERE student_id IS NOT NULL;
CREATE UNIQUE INDEX CONCURRENTLY IF NOT EXISTS announcement_reads_guardian
    ON announcement_reads (tenant_id, guardian_id, announcement_id)
    WHERE guardian_id IS NOT NULL;
CREATE UNIQUE INDEX CONCURRENTLY IF NOT EXISTS announcement_reads_student
    ON announcement_reads (tenant_id, student_id, announcement_id)
    WHERE student_id IS NOT NULL;
SET lock_timeout = '5s';
ALTER TABLE announcement_reads DROP CONSTRAINT IF EXISTS announcement_reads_tenant_id_guardian_id_announcement_id_key;
RESET lock_timeout;

-- +goose Down
SET lock_timeout = '5s';
ALTER TABLE announcement_reads DROP CONSTRAINT IF EXISTS announcement_reads_one_reader;
ALTER TABLE announcement_reads DROP CONSTRAINT IF EXISTS announcement_reads_student_fk;
DROP INDEX CONCURRENTLY IF EXISTS announcement_reads_student;
DROP INDEX CONCURRENTLY IF EXISTS announcement_reads_guardian;
ALTER TABLE announcement_reads ADD CONSTRAINT announcement_reads_tenant_id_guardian_id_announcement_id_key
    UNIQUE (tenant_id, guardian_id, announcement_id);
ALTER TABLE announcement_reads DROP COLUMN IF EXISTS student_id;
ALTER TABLE announcement_reads ALTER COLUMN guardian_id SET NOT NULL;

ALTER TABLE audit_log DROP COLUMN IF EXISTS student_id;

DROP INDEX CONCURRENTLY IF EXISTS notifications_student;
ALTER TABLE notifications DROP CONSTRAINT IF EXISTS notifications_one_recipient_m8r33;
ALTER TABLE notifications DROP CONSTRAINT IF EXISTS notifications_one_recipient;
ALTER TABLE notifications ADD CONSTRAINT notifications_one_recipient CHECK (num_nonnulls(guardian_id, user_id) = 1);
ALTER TABLE notifications DROP CONSTRAINT IF EXISTS notifications_student_fk;
ALTER TABLE notifications DROP COLUMN IF EXISTS student_id;

ALTER TABLE absences DROP CONSTRAINT IF EXISTS absences_actor;
ALTER TABLE absences DROP COLUMN IF EXISTS by_student;

DROP INDEX CONCURRENTLY IF EXISTS otp_live;
CREATE INDEX CONCURRENTLY IF NOT EXISTS otp_live
    ON otp_challenges (tenant_id, mobile, created_at DESC)
    WHERE consumed_at IS NULL;
ALTER TABLE otp_challenges DROP CONSTRAINT IF EXISTS otp_challenges_scope_check;
ALTER TABLE otp_challenges DROP COLUMN IF EXISTS scope;

DROP INDEX CONCURRENTLY IF EXISTS sessions_student;
ALTER TABLE sessions DROP CONSTRAINT IF EXISTS sessions_one_principal_m8r33;
ALTER TABLE sessions DROP CONSTRAINT IF EXISTS sessions_one_principal;
ALTER TABLE sessions ADD CONSTRAINT sessions_one_principal CHECK (num_nonnulls(user_id, guardian_id, platform_user_id) = 1);
ALTER TABLE sessions DROP CONSTRAINT IF EXISTS sessions_client_check_m8r33;
ALTER TABLE sessions DROP CONSTRAINT IF EXISTS sessions_client_check;
ALTER TABLE sessions ADD CONSTRAINT sessions_client_check CHECK (client IN ('web','driver_app','parent_app','staff_app'));
ALTER TABLE sessions DROP CONSTRAINT IF EXISTS sessions_student_fk;
ALTER TABLE sessions DROP COLUMN IF EXISTS student_id;

DROP INDEX CONCURRENTLY IF EXISTS students_active_login_mobile;
ALTER TABLE students DROP CONSTRAINT IF EXISTS students_app_access_mobile;
ALTER TABLE students DROP CONSTRAINT IF EXISTS students_language_check;
ALTER TABLE students DROP CONSTRAINT IF EXISTS students_mobile_check;
ALTER TABLE students DROP COLUMN IF EXISTS language;
ALTER TABLE students DROP COLUMN IF EXISTS app_access;
ALTER TABLE students DROP COLUMN IF EXISTS mobile;

ALTER TABLE tenant_settings
    DROP COLUMN IF EXISTS student_self_absence,
    DROP COLUMN IF EXISTS student_login_enabled;
RESET lock_timeout;
