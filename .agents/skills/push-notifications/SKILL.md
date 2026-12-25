---
name: push-notifications
description: "Implement transactional notification outbox enqueueing, FCM HTTP v1 worker delivery, en/gu/hi localization, dedupe keys, token cleanup, and Rev R staff/crew/guardian alert routing."
---
# Push Notifications & Alert Routing (`/push-notifications`)

Rules: `bash .agents/scripts/docsec.sh docs/05-domain-rules.md "6. Notifications"`, `docs/02 A10 & A36`.

- **Transactional Enqueueing**: Insert into `notifications` inside the same DB transaction as the boarding, trip, or alert write using deterministic `dedupe_key` (`<event>:<entity_id>:<recipient>`) + `ON CONFLICT DO NOTHING`.
- **Recipient Routing (Rev R)**:
  - **Guardians**: Active `student_guardians` with live app sessions (`boarded`, `alighted`, `trip_started`, `arrived_school`, `delay`, `approaching`, `trip_cancelled`, `absence_ack`, `request_update`, `announcement`), rendered in the guardian's saved `en`/`gu`/`hi` language. Append `(delayed update)` when event age > 10 min. Never include photos or another child's name.
  - **School Staff (`M8R.27`, `M8R.28`)**: High/critical alerts (`left_on_bus`, `not_on_bus`, `late_start`, `unit_offline`, `not_dropped`, `inspection_failed`, `tamper`, `power_cut`) call `QueueAlertStaffPush` (campus owner/admin/transport manager app sessions + portal 10 s bell `useOpenAlerts`).
  - **Bus Crew (`M8R.13`)**: Empty-bus `left_on_bus` also calls `QueueAlertCrewPush` (running/recent trip's attendant, else driver; desk-only when no trip exists until `M8R.26`).
  - **SOS Channel**: Kept **dormant** in Phase 1 (`SOS_ENABLED=false`; unit `SOS` stored `ignored`); route Rev R safety alerts on the `alerts` channel (`event = 'alert'`).
- **Worker Delivery**: `FOR UPDATE SKIP LOCKED` lease, live non-revoked session check, stdlib service-account JWT (~55 min cache), 30 s → 2 m → 10 m backoff (4 tries), retire token only on token-specific `UNREGISTERED`/`SENDER_ID_MISMATCH`/`INVALID_ARGUMENT`. Test rollback, dedupe, language rendering, and two-school isolation against a fake FCM server. End with `### Next Step`.
