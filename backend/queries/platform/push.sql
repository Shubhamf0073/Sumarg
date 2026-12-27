-- Worker → push sender (M4.4, docs/02 A10, docs/05 §6). Runs as sf_platform: the claim is cross-tenant by design,
-- every other query names the row's tenant.

-- name: ClaimPush :many
-- Worker → push rows due for sending, oldest first, with what the sender needs to render and route them: the
-- guardian's or student's language and app switch, the staff user's active flag, the school's sms_fallback.
UPDATE notifications n
SET next_attempt_at = now() + make_interval(secs => @lease_secs::double precision)
FROM (SELECT q.id, q.tenant_id,
             coalesce(g.language, st.language, 'en')::text AS language,
             CASE WHEN q.guardian_id IS NOT NULL THEN coalesce(g.app_enabled, false)
                  WHEN q.student_id IS NOT NULL THEN (coalesce(ts.student_login_enabled, false)
                                                      AND coalesce(st.app_access, false)
                                                      AND st.status = 'active'
                                                      AND coalesce(st.transport, false))
                  ELSE coalesce(u.is_active, false) END::boolean AS recipient_ok,
             coalesce(ts.sms_fallback, false)::boolean AS sms_fallback
      FROM notifications q
      LEFT JOIN guardians g ON g.tenant_id = q.tenant_id AND g.id = q.guardian_id
      LEFT JOIN students st ON st.tenant_id = q.tenant_id AND st.id = q.student_id
      LEFT JOIN users u     ON u.tenant_id = q.tenant_id AND u.id = q.user_id
      LEFT JOIN tenant_settings ts ON ts.tenant_id = q.tenant_id
      WHERE q.status = 'queued' AND q.channel = 'push' AND q.next_attempt_at <= now()
      ORDER BY q.next_attempt_at
      LIMIT @row_limit
      FOR UPDATE OF q SKIP LOCKED) c
WHERE n.id = c.id AND n.tenant_id = c.tenant_id
RETURNING n.id, n.tenant_id, n.guardian_id, n.user_id, n.student_id, n.event, n.title, n.body, n.data, n.attempts, n.created_at,
          c.language, c.recipient_ok, c.sms_fallback;

-- name: LivePushTokens :many
-- Worker → the recipient's tokens that may be pushed to: not marked invalid, on an app session (parent app for a
-- guardian, student app for a student, any app for a staff user) that is neither revoked, expired nor read-only.
SELECT p.id, p.platform, p.fcm_token
FROM push_tokens p
JOIN sessions s ON s.tenant_id = p.tenant_id AND s.id = p.session_id
WHERE p.tenant_id = @tenant_id::bigint AND p.invalid_at IS NULL
  AND s.revoked_at IS NULL AND s.expires_at > now() AND NOT s.read_only AND s.platform_user_id IS NULL
  AND s.client <> 'web'
  AND ((s.guardian_id = sqlc.narg(guardian_id)::bigint AND s.client = 'parent_app')
    OR (s.student_id = sqlc.narg(student_id)::bigint AND s.client = 'student_app')
    OR s.user_id = sqlc.narg(user_id)::bigint)
ORDER BY p.updated_at DESC
LIMIT 10;                                            -- the newest devices; keeps a row's sends within its lease

-- name: InvalidatePushToken :execrows
-- Worker → FCM said the token is no longer valid (UNREGISTERED, SENDER_ID_MISMATCH, INVALID_ARGUMENT on message.token): never
-- pushed to again until the app registers it anew.
UPDATE push_tokens SET invalid_at = now()
WHERE tenant_id = @tenant_id::bigint AND id = @id::bigint AND invalid_at IS NULL;

-- name: DeferPush :execrows
-- Worker → the sender can't send at all for now (FCM auth/config, ErrPushAuth): try again later without counting a
-- try, so an outage doesn't fail every queued push (human decision 2026-12-16, after review).
UPDATE notifications
SET error = @err_text::text, next_attempt_at = now() + make_interval(secs => @delay_secs::double precision)
WHERE tenant_id = @tenant_id AND id = @id AND status = 'queued' AND channel = 'push';

-- name: SettlePush :execrows
-- Worker → a push row is done (sent, skipped or failed for good). Unlike SettleNotification its data is kept (the
-- deep link and facts; no secret in it).
UPDATE notifications
SET status = @status, sent_at = CASE WHEN @status = 'sent' THEN now() END, error = sqlc.narg(err_text),
    attempts = attempts + CASE WHEN @status = 'skipped' THEN 0 ELSE 1 END
WHERE tenant_id = @tenant_id AND id = @id AND status = 'queued' AND channel = 'push';
