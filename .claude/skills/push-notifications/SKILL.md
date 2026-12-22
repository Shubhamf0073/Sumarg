---
name: push-notifications
description: Use for parent/staff notifications — enqueueing in the business transaction, FCM HTTP v1 sending from the worker, templates per language, dedupe, token cleanup, deep links.
---
# Notifications (FCM HTTP v1)

Rules: `docsec.sh docs/05-domain-rules.md "6. Notifications"`, decision docs/02 A10.

- **Enqueue** = insert into `notifications` in the same transaction as the boarding/alert/trip change, with
  `dedupe_key` (`<event>:<entity id>:<recipient>`) and `ON CONFLICT DO NOTHING`. Recipients: guardians of the
  student (`student_guardians`) who have app sessions; staff by role/campus for alerts — a high/critical alert
  calls `QueueAlertStaffPush` (owner/admin/transport manager of the campus; they sign in to the app since M8R.27
  and see it in the portal bell, M8R.28). Crew: `left_on_bus` (Rev R empty-bus scan found cards, M8R.13) also calls
  `QueueAlertCrewPush` — the trip's attendant, else its driver; one alert and one push per ignition-off.
- **Worker** (platform pool): claim `status='queued' AND next_attempt_at <= now()` with `FOR UPDATE SKIP LOCKED`;
  send to every valid `push_tokens` row of the recipient's sessions; OAuth2 token from the service account cached
  ~55 min; backoff 30 s → 2 m → 10 m; `UNREGISTERED`/`INVALID_ARGUMENT` → mark token invalid; give up after 4 tries.
- Payload: `notification` (title/body in the guardian's language) + `data.screen` deep link; Android channel per
  severity (SOS channel = high importance, sound); iOS `interruption-level` time-sensitive for SOS only. The SOS
  channel is **dormant** for Rev R (no SOS in Phase 1, docs/02 A34: a unit `SOS` is stored `ignored`) — keep it,
  but new safety alerts (`left_on_bus`) go on the alerts channel (`event` 'alert'). A crew tap on an alert push
  opens nothing yet (only staff have the inbox).
- Late updates (event older than 10 min) add "(delayed update)". Never put photos or other children's names in a push.
- SMS only for OTP and the optional fallback (`tenant_settings.sms_fallback`), via the gateway adapter.
- Tests: rollback ⇒ no notification; duplicate event ⇒ one row; language selection; token cleanup; fake FCM server.
