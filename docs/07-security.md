# 07 — Security and privacy

## 1. Phase 1 floor (must hold at go-live)

| # | Control | Where |
|---|---|---|
| S1 | **Tenant isolation**: forced RLS on every tenant table, composite FKs, tenant from the session only, pools refuse the wrong role, depguard keeps tenant code away from BYPASSRLS code | `platform/db`, schema, `.golangci.yml`, integration tests (two tenants) |
| S2 | **Parent scope**: every parent request checks the student/route/trip belongs to the guardian's children; live position only while that child's trip runs | `internal/parent`, tests |
| S3 | Staff passwords Argon2id, no login oracle, backoff not lockout *(Cargo)*; driver PIN with backoff and device binding | `internal/tenant/auth` |
| S4 | Parent OTP: HMAC-stored, 5 min, 5 tries, per-mobile and per-school rate limits, SMS only to invited guardians, same response otherwise; the code waits for the worker AES-GCM-sealed in the outbox and is wiped once settled | `internal/tenant/auth`, `internal/shared/otp`, `internal/worker` |
| S5 | Sessions: token `<tenant_id>.<token>`, only sha256 stored, revoke on logout/role change; apps keep the token in the OS keystore (`expo-secure-store`) | |
| S6 | Superadmin passkeys only; installer role limited to unit installation screens | `internal/admin` |
| S7 | **Units**: per-unit secret (argon2id in DB, encrypted NVS on device), MQTT ACL to own topics, tenant from DB not topic, max packet 64 KB, per-unit rate limit, JSON schema validation, unknown units refused and counted | `internal/ingest` |
| S8 | **Firmware**: Secure Boot v2 + flash encryption (release) + NVS encryption on production units; OTA images ECDSA-signed with an offline key and verified on the unit; rollback | docs/14 §8–9 |
| S9 | TLS everywhere: Cloudflare Full (strict) for the app; Let's Encrypt on `devices.` with ISRG Root X1 pinned; HSTS | Nginx, firmware |
| S10 | Origin exposure: `devices.` is DNS-only, so the server IP is public → host firewall allows 443 to the app vhost only from Cloudflare ranges, 443 for `devices.` (firmware path only) and 8883; everything else closed | ufw, Nginx |
| S11 | Input validation from huma tags; SQL only via sqlc; photos accepted only as JPEG ≤ 64 KB (magic bytes checked), served only through the API with `Content-Type: image/jpeg` + `X-Content-Type-Options: nosniff` | ingest, api |
| S12 | Secrets: `.env`/`db.env` split *(Cargo)*; FCM service-account file outside the image (chmod 600); SMS API key in `.env` | infra |
| S13 | Audit: tenant `audit_log` + `platform_audit_log`, append-only; manual boardings, voids, support views, unit allocation all audited | |
| S14 | Backups encrypted off-site *(Cargo)*; photos excluded from off-site backups (short-lived) | `backup.sh` |
| S15 | Supply chain: approved-deps list + hooks *(Cargo S26)*; firmware libraries pinned in `platformio.ini`; app deps via `expo install` | `.agents/` |
| S16 | App: no third-party analytics/ads SDKs; crash reporting only via EAS/OS-level reports without personal data | `mobile/` |
| S17 | Store-review login: a fixed OTP is accepted **only** for school code `demo`, only for `DEMO_REVIEW_MOBILES`, only while `DEMO_REVIEW_LOGIN=on`; every use is audit-logged; the demo tenant holds fictional data only; the code is rotated after each review | `internal/tenant/auth` (M9.3) |
| S18 | Onboarding data: school spreadsheets arrive over a channel the school controls (their email/drive link to Previa's role mailbox), are imported once and deleted from laptops within 7 days; import errors reports show row numbers, not children's details | `onboarding/` |

## 2. Phase 2 hardening
X.509 client certificates per unit (mutual TLS) · NTAG 424 DNA cards with SUN authentication (cloning-resistant) ·
BLE installer tool with signed sessions · anomaly detection on taps (same card on two buses) · penetration test of
the app API · MDM-style app attestation (Play Integrity / App Attest) for driver devices.

## 3. Children's data (DPDP Act 2023 + DPDP Rules 2025)

- **Roles:** the school is the data fiduciary; **Previa is its data processor** under a data processing agreement
  signed at onboarding (purpose, retention, security, breach notice within 72 h, deletion at the end).
- **Basis:** the DPDP Rules' Fourth Schedule exempts an educational institution's tracking and monitoring done in the
  interest of the safety of enrolled children, and a transport provider engaged by the institution when it tracks the
  real-time location of children travelling to and from it — from the verifiable-parental-consent and no-tracking
  rules. Sumarg stays inside that purpose:
  - location only during trips; parents see a bus only while their child's trip runs;
  - boarding events and a photo per tap only to confirm who boarded (no face templates, no recognition) — *Rev R
    (2026-12-18, docs/02 A33): no boarding photos; UHF card reads on the bus only, kept as boarding events;*
  - *Rev R: position will come from the bus's own tracker via its vendor's API (A34): only during trips, same
    limits; none until that API is live. Phase 1 has no SOS;*
  - no profiling, advertising, analytics SDKs or sale of data; no secondary use (the sustainability module, Phase 3,
    uses bus data, not children's).
- **Minimisation:** the unit holds first names only; the app shows a parent only their own children; crew see names,
  stop and special-needs notes for their own trip only.
- **Retention:** photos 30 days (boarding and incident photos alike — human decision 2026-12-17), raw positions 30 days (both school-configurable within limits), boardings for the
  package + 1 year, left students anonymised after 1 year, login OTP challenges and code-SMS rows 24 h (docs/05 §9).
- **Rights:** parents can ask the school for their child's records; the school exports them from the portal
  (Phase 1: CSV of boardings + trip times for that student).
- **Breach:** platform incident runbook (docs/06 §9) includes notifying the school within 24 h so it can meet the
  72-hour reporting duty.
- Have the DPA and the in-app privacy notice reviewed by a lawyer before the first school (docs/09 L1).
- **Privacy notice, Phase 1 on Rev R (M8R.10, M8R.30, 2026-12-18):** the notice and store labels (docs/15) describe what is
  collected today: the UHF card read on the bus (board/alight time, bus, trip), no photos of children, no location
  from the unit, no SOS, and the **crew phone's precise location only while a trip is running** (including in the
  background with the screen locked, for crew only after an in-app prominent disclosure; used solely to detect return
  to the school campus to end the trip automatically — never shown on a live map, never attached to manual marks,
  and deleted on the school's `position_retention_days`). Bus position from the tracker vendor's API (A34) is added to
  the notice when M8R.2 goes live, together with the parent live map, ETA and stop names (`features.live_location` from
  `GET /api/me`: config `LIVE_LOCATION_ENABLED` and the school's `tenant_settings.live_location`, M8R.11 — the notice
  goes out before either is turned on for a school).
- **Multi-institution & optional Student app login (M8R.32–M8R.33, M8R.36–M8R.37, docs/02 A40, 2026-12-27):**
  - Institutions (`tenants.institution_kind IN ('school','university','trust')`) remain the data fiduciary; Previa
    remains the data processor. `student_login_enabled` and `student_self_absence` both default to **`false`**, so K-12
    schools keep minor students off direct app sign-in unless the institution explicitly enables student login and
    enrolls individual students (`students.app_access = true` + 10-digit `students.mobile`).
  - **Self-only `404` scope & minimization:** a `student_app` session sees only that student's own profile, last 4 hex
    characters of their active UHF card (`card_last4` on the live-ticking IST Digital Campus Bus Pass — never the full
    raw EPC or linked guardian phone numbers), own assigned routes/trips/boardings, own notifications, and own absences;
    every foreign or disabled resource returns `404 not_found`. Student phones **never** collect or transmit GPS
    location.
  - **Audit & revocation hygiene:** disabling `student_login_enabled` or `app_access`, changing `status`/`transport`, or
    rotating `students.mobile` revokes `sessions` for that student in the same transaction; append-only `audit_log`
    records boolean flags (`has_mobile`, `mobile_changed`) rather than raw student phone numbers; student self-absence
    creation and cancellation atomically co-notify active linked guardians.

## 4. Threats specific to this product

| Threat | Control |
|---|---|
| Card swapping / proxy taps | no boarding photos on Rev R (`docs/02 A33`); door + after-stop cabin reconciliation flags missing riders (`not_on_bus`) and empty-bus `left_on_bus` mismatches, unknown-card alert, and crew manual/QR check |
| Stalker uses a parent's phone/app | 90-day sessions bound to install; school can revoke a guardian; live only during trips |
| Fake unit floods the broker | per-unit secret; unknown uids refused before argon2; connect rate limit per IP; max units; 10 s for TLS + CONNECT; failed connects back off per uid + address (server-side refusals refunded). Accepted: someone behind the same carrier NAT address as a bus, knowing its printed uid, can back that one bus off (≤ 15 min) with wrong secrets |
| Stolen unit | `retired` status refuses connect; flash encryption keeps the secret unreadable |
| Malicious firmware | Secure Boot v2 + signed OTA; signing key offline |
| Driver disables tracking | power-cut/tamper events; unit offline alert during trip windows |
| Data loss when offline | 7-day flash journal with seq (`docs/02 A35`); replay; gaps detected server-side |
