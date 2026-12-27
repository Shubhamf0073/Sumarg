-- Worker → notification outbox (docs/02 A10). Runs as sf_platform; the claim is cross-tenant by design, every
-- write names the row's tenant.

-- name: ClaimSMS :many
-- Worker → SMS due for sending: login codes ('otp') first, then invites ('invite'), each oldest first, so a
-- school inviting every parent at once never holds up a login code. Supports both guardian and student recipients
-- (M8R.33). Claimed by pushing next_attempt_at out by a lease, in a short transaction; the SMS is sent after it
-- commits, and each row is settled on its own. stale: a login code (5 min) has expired.
UPDATE notifications n
SET next_attempt_at = now() + make_interval(secs => @lease_secs::double precision)
FROM (SELECT q.id, q.tenant_id,
             coalesce(g.mobile, st.mobile, '')::text AS mobile,
             CASE WHEN q.guardian_id IS NOT NULL THEN coalesce(g.app_enabled, false)
                  ELSE (coalesce(ts.student_login_enabled, false) AND coalesce(st.app_access, false)
                        AND st.status = 'active' AND coalesce(st.transport, false)) END::boolean AS app_enabled,
             t.code AS school_code, t.short_name, t.is_demo
      FROM notifications q
      JOIN tenants t ON t.id = q.tenant_id
      LEFT JOIN guardians g ON g.tenant_id = q.tenant_id AND g.id = q.guardian_id
      LEFT JOIN students st ON st.tenant_id = q.tenant_id AND st.id = q.student_id
      LEFT JOIN tenant_settings ts ON ts.tenant_id = q.tenant_id
      WHERE q.status = 'queued' AND q.channel = 'sms' AND q.event IN ('otp', 'invite')
        AND q.next_attempt_at <= now()
      ORDER BY q.event <> 'otp', q.next_attempt_at
      LIMIT @row_limit
      FOR UPDATE OF q SKIP LOCKED) c
WHERE n.id = c.id AND n.tenant_id = c.tenant_id
RETURNING n.id, n.tenant_id, n.student_id, n.event, n.dedupe_key, coalesce(n.data ->> 'box', '')::text AS box, n.attempts,
          (n.event = 'otp' AND n.created_at < now() - interval '5 minutes')::boolean AS stale,
          c.mobile, c.app_enabled, c.school_code, c.short_name, c.is_demo;

-- name: SettleNotification :execrows
-- Worker → a row is done (sent, skipped or failed for good). The sealed code is wiped either way.
UPDATE notifications
SET status = @status, sent_at = CASE WHEN @status = 'sent' THEN now() END, error = sqlc.narg(err_text),
    attempts = attempts + CASE WHEN @status = 'skipped' THEN 0 ELSE 1 END, data = '{}'
WHERE tenant_id = @tenant_id AND id = @id AND status = 'queued';

-- name: RetryNotification :execrows
-- Worker → a send failed and may be retried after the delay.
UPDATE notifications
SET attempts = attempts + 1, error = @err_text::text, next_attempt_at = now() + make_interval(secs => @delay_secs::double precision)
WHERE tenant_id = @tenant_id AND id = @id AND status = 'queued';

-- name: PurgeOTPChallenges :execrows
-- Worker, hourly → parent-login challenges older than 24 h (mobile and IP, kept for nothing after the 1 h limit
-- window; docs/07 §3). Cross-tenant by design: the rows are expired in every school.
DELETE FROM otp_challenges WHERE created_at < now() - interval '24 hours';

-- name: PurgeOTPNotifications :execrows
-- Worker, hourly → settled login-code SMS rows older than 24 h (the code itself was wiped when it settled).
DELETE FROM notifications
WHERE event = 'otp' AND status <> 'queued' AND created_at < now() - interval '24 hours';
