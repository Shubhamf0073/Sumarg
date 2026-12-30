# 08 — Build plan

**Current milestone: M12**

`/next` picks the first unchecked task (`- [ ]`) in the current milestone. A task marked `- [-]` is parked, blocked or
dropped (its line says what it waits for, or why) and is never picked; turn it into `- [ ]` when it is unblocked. Tags: **[opus]** = switch to Opus for this task;
**[review]** = `/review-task` before ticking; **[hw]** = needs the bench board on the desk (human present);
**[human]** = done by a person outside the repo (orders, contracts, registrations) — Claude prepares, never commits spend.
Estimates = focused days for one developer driving Claude Code. Three lanes after M1: backend, app/portal, firmware.

Already done in this folder (docs/11): Go platform packages (from Cargo + Previa Fleet protocol/devicesecret/argon2id),
`platform/db` with 6 passing two-school isolation tests on this schema, goose baseline, sqlc config + first queries,
lint rules, Dockerfile, compose with ingest, Nginx with the devices vhost, firmware project with the boarding ledger
and its host tests, Expo app config.

### M0 — Repo and local loop (0.5 d)
- [x] M0.1 New repo from this folder; `make tools`; `make dev-db migrate test test-integration` green; CI green — backend/Go green locally (sqlc pinned v1.31.1); frontend/mobile typecheck+lint stay red until M0.5 adds tsconfig/biome/src; CI green pending first push
- [x] M0.2 Sumarg config struct (`PLATFORM_DATABASE_URL`, `SECRETS_KEY`, MQTT, FCM, SMS, Maps); `Setup` hook in `platform/app` (same change as Cargo M0.2 — copy it if Cargo did it first) **[review]**
- [x] M0.3 Pools + request tx middleware + readiness (copy from Cargo M0.3) **[review]** — built from platform/db (Cargo repo not on disk); `db.RequestTx` buffers the response and commits before sending
- [x] M0.4 huma + error mapping + `schoolfleet openapi` + `make gen-api` for portal and app — huma v2.40.0; one flat error body with `fields`; spec has no paths until M1 (`/api/healthz` stays plain text for Nginx); biome/tsc stay red until M0.5
- [x] M0.5 Portal skeleton (demo CSS, router, `/admin` lazy) and Expo app skeleton (expo-router, auth stack, two tab sets, API client) — `npx expo install --fix` — portal: tsc/biome/build green, `/admin` lazy chunk; app: tsc/biome/jest green, expo install --fix only bumped react-native 0.81.5; no sign-in or real screens yet (M1.2+)

### M1 — Tenancy, auth, onboarding (2.5 d)
- [x] M1.1 Isolation suite: catalog check (every tenant table forced RLS, no DELETE grant), parent-scope walker (every `/parent/*` route with another guardian's ids → 404) **[opus] [review]** — `internal/isolation`: catalog check (also role not super/bypassrls/owner, UNIQUE (tenant_id, id), composite FKs both sides, SECURITY DEFINER allowlist; verified by injecting faults) + walker with self-tests; real walk in `cmd/schoolfleet` finds 0 parent ops until M1.2 wires `Auth`/middleware
- [x] M1.1a Isolation follow-ups (review minors): sf_app reaches no view/matview without `security_invoker`; partition functions not executable by sf_app + `search_path` set; no FK targets a `noCompositeKey` table; policy `polroles`/`polcmd`/permissive checked; M1.2 must wire walker `Auth` and keep the positive control mandatory
- [x] M1.2 Portal login + sessions (copy Cargo auth), driver PIN login with install binding; wire `isolation.Walk.Auth` in `cmd/schoolfleet/parent_scope_integration_test.go` (real parent session, main's middleware) — never relax the own-id positive control **[opus] [review]** — Cargo (`previalogistic`) has no auth code yet, so `internal/tenant/auth` is new, built to Cargo ADR-0010 + docs/05 §10: login/pin/logout/me, `X-Install-Id` device binding, attempt claimed before verify (no parallel-guess race), one driver session (row lock), `db.Resolver` returns a ctx with the principal, `db.Tenants`, `mountAPI` default-protects every route, `APP_DOMAIN` → portal Origin; portal login page + shell guard; walker signs A/B/C in through `mountAPI` (+ `/api/me` check; fault-injected: leak and all-404 both fail)
- [x] M1.3 Parent OTP login (SMS gateway adapter + stub), rate limits, 90-day app sessions, push-token registration **[opus] [review]** — `internal/tenant/auth` otp + push-token; code HMAC'd (HKDF keys, `internal/shared/otp`), AES-GCM-sealed in the outbox, sent by `internal/worker` (lease claim, send outside tx, 24 h purge; stub + MSG91, 2factor refused at start); per-IP limiter `platform/ratelimit`; `platform/app` Runtime.Workers (copy to Cargo); migration 00003 indexes; app OTP screens + X-Install-Id + push registration; walker signs in via real OTP
- [x] M1.3a OTP follow-ups (review): launch-day burst vs 10 SMS/school/min (raise or lift during onboarding? decide before the first school); even request/verify timing for invited vs unknown mobiles and known vs unknown school; M4.4 must push only to tokens whose session is live (revoked sessions' push_tokens stay unretired); state that a presented token from another school isn't revoked; API reachable only via Nginx (X-Forwarded-For trust, with M1.2a); push-token endpoint has no rate limit; MSG91 request shape to verify on the live account (R9); iOS push token is APNs, not FCM (M4.4/M5.3) **[review]**
- [x] M1.2a Auth follow-ups (review): per-user backoff alone lets an attacker hold one user's login closed — M1.3's per-IP and per-school limits must cover `/auth/login` and `/auth/app/pin` too (or let a correct secret through at a reduced rate); trust `X-Forwarded-For` only from the Nginx hop once per-IP limits use it; `db.Resolved.Ctx` must derive from `r.Context()` (not enforced); support-view sessions (platform user) are refused until built; `.env.example` `PORTAL_SESSION_*`/`APP_SESSION_DAYS` are not read (lifetimes are fixed in code/SQL) **[review]**
- [x] M1.2b Sign-in follow-ups (M1.2a review): known device (driver install with a past session; portal
  `__Host-sf_dev` cookie) past the 50/day cap at a reduced rate; backoff-table-full warning; cap warning once per
  user per 24 h; `users.locked_until` dropped (00005, approved) + `sessions_user` index; proxy-hop deploy checklist
  in docs/06 §1 (run by the human at the first deploy)
- [x] M1.4a Admin passkeys **[review]** — Cargo has no passkey code (no local folder; `previalogistic` has only the
  admin-portal design), so `internal/admin/adminauth` is new, on go-webauthn (approved): one-time enrolment link
  (`migrate create-admin`, 15 min, `#fragment`, sha256 only, replaces earlier links, audited) → discoverable passkey
  (UV + resident key required) → `__Host-sf_admin` session (absolute `ADMIN_SESSION_HOURS`, back in `.env.example`),
  Origin + own CSRF cookie on writes, no fixation, clone (sign count) refused; ceremonies single-use in memory
  (5 min, per-IP 30/10 min, capped); `/api/admin/*` default-closed and never in a tenant tx; `httpx.ClientIP` shared;
  `/admin/login` + `/admin/enrol` + admin shell; software passkey (`passkeytest`) drives the real verification in
  tests. Admin host left as is — open question V13
- [x] M1.4c Admin auth follow-ups (M1.4a review): audit admin sign-in/sign-out and clone (sign-count) refusals in
  `platform_audit_log` (the refusal row outside the rolled-back tx); alert on the "ceremony store full" warning and
  note in docs/06 that ceremonies are in memory (a restart drops those in progress; a distributed flood can 429 real
  admins for ≤ 5 min); local dev: passkeys work only on `http://localhost:5173` (RP ID `localhost`, not 127.0.0.1,
  not with `APP_DOMAIN` set locally) — force it or document it in the README
- [x] M1.4b Onboarding wizard (school, campuses, settings, owner, package) **[review]** — moving a school to `live`
  sets `go_live_on` to today (IST) if empty, in the same save (the OTP launch window, docs/05 §10, M1.3a); routes use
  `adminauth.Require` per role — `internal/admin/schools`: wizard in one platform tx (+ `platform_audit_log`), board,
  school page, `PATCH …/onboarding` conditional on `from_stage`, new password link; owner gets an unusable password +
  one-time set-password link (`user_secret_links`, 00006, approved option A: sha256 only, 72 h, single use) →
  `POST /api/auth/set-password` (link checked read-only before Argon2, ends the user's sessions); write = superadmin +
  support, read = + billing, installer; portal `/admin/schools{,/new,/:id}` + `/set-password`
- [x] M1.4d Wizard follow-ups (M1.4b review): admin GETs in a READ ONLY platform tx (`InPlatformReadOnly`); stages
  may move back but not out of `live` (422 `stage_live`); `live` stores at most today IST (a future planned date →
  today); wizard constraint violations → 409 `duplicate` / 422 `mobile_invalid` / `value_invalid`; Nginx `sf_login`
  zone on `/api/auth/set-password`; cancel a login's unused set-password links (DELETE) and deactivate a school
  login from /admin (sessions ended, links spent; audited), reactivate it with a new link (old password dropped) so
  a school's only owner is never locked out
- [x] M1.4e Billing in /admin: school status changes (conditional on `from_status`, allowed transitions) and package
  edits (billing role, audited)
- [x] M1.5a School setup base + campuses **[review]** — `internal/tenant/perms` (docs/05 §2 code names, campus
  scope → 404), `internal/tenant/audit.Record` (audit_log in the request tx; client IP on the principal),
  `permissions` in `/api/me`; `/school/campuses` list/get/create/patch (`campuses.version`, 00008; deactivate only
  when nothing active is on it); portal Settings → Campuses
- [x] M1.5a1 Review minors (M1.5a): integration tests that a suspended school's (read-only) portal session gets
  campus writes refused cleanly (status/code, not a 500), and that a parent session's `/api/me` `permissions` is
  only `children` and `/school/*` → 403 — `auth.RequireWrite` → 423 `tenant_read_only` before any query (was a
  500 from the READ ONLY tx); M1.5b–d write services use it
- [x] M1.5b Vehicles: `/school/vehicles` list/get/create/patch (campus-scoped `transport`, version lock, document
  expiries, status active/off_road/retired); portal Fleet → Vehicles. M1.5b/c and M2 (vehicles, users, routes,
  students): refuse to attach a row to an inactive campus — the M1.5a deactivation check can't see an insert racing
  it on another connection (M1.5a review)
- [x] M1.5c School users **[review]** — `/school/users`: portal roles get an unusable password + one-time
  set-password link (`user_secret_links`, as M1.4b), crew a random 6-digit PIN shown once (`must_change_secret`);
  nobody grants a role above their own (admin can't make or edit an owner; transport managers can't manage users),
  nobody changes their own role/campus, the last active owner can't be deactivated; deactivate ends sessions
- [x] M1.5d Crew: driver/attendant compliance records (`crew`, licence required for drivers, expiries); portal
  Fleet → Crew. Driver ↔ attendant on the user moves the record's kind (no licence → 422 `licence_required`);
  blocking a driver with no record / an expired licence is open (docs/09 V15, M2.1/M3)
- [x] M1.5e Change own secret (M1.5c follow-up: a PIN shown to the admin stays in use until then):
  `POST /api/crew/me/pin` (current PIN + new 6-digit PIN, backoff as sign-in, clears `must_change_secret`, ends the
  user's other sessions) and a portal "change password" for staff; the driver app forces the change screen while
  `must_change_secret` is set; then the portal's PIN card can say "they must change it" — also the app's driver/attendant PIN
  sign-in screen (there was none); the server refuses a crew session on an admin-set PIN everything but `/me`, the
  change, push-token and logout (403 `secret_change_required`); `POST /api/me/password` + portal `/account`

### M2 — Routes, students, cards (2.5 d)
- [x] M2.1 Routes + stops map editor (portal), Routes API once on save → polyline + offsets **[review]** —
  `/school/routes` list/get/create/patch (transport, campus scope → 404, version lock → 409 `route_changed`; vehicle
  and driver/attendant on the route's campus → else 409 `assignment_campus`, active + right kind → else
  `assignment_invalid`, unchanged ones re-checked only for campus on a move; licences flagged only, V15) and
  `GET/PUT …/{id}/stops` (≤ 25, kept by id, removed ones deactivated at seq 100+, a student still on one → 409
  `stop_in_use`); `platform/maps` Routes API client (8 s, no redirects, key only in a header) called once per save,
  only when the ordered positions changed or no path is stored (campus = to_school destination / from_school origin);
  offsets from the legs, else typed ones kept; a failed/unconfigured call saves without a path, `routing_failed`; a new
  campus/direction clears the path. Portal Routes list + lazy map editor (`/routes/:id`, click to add, drag, reorder;
  table fallback without a key). The request tx holds its pool connection during the call (≤ 8 s)
- [x] M2.1a Route follow-ups (M2.1 review): a campus lat/lon edit clears the paths of all its routes and bumps their
  versions (a stops save racing it → 409 `route_changed`; audited `paths_cleared`). Moved on: student → stop
  assignment locks the stop FOR SHARE and checks `is_active` (M2.2); refuse a stops save while the route's trip runs
  (M3); per-route singleflight / rate limit on Routes calls only if double saves show up in logs
- [x] M2.2 Students CRUD + stop assignment (lock the stop FOR SHARE, active only — M2.1a; bulk CSV/XLSX import of all onboarding templates is M9.2):
  `/api/school/students` list (q / route_id / status, paged by id) / get / create / patch (transport; campus scope →
  404; version → 409 `student_changed`; taken admission no → 409 `duplicate`); each direction's route + stop together
  (else 422), dropped without transport; the route locked FOR SHARE (in scope else 404, same campus else 409
  `assignment_campus`, right direction + active else `assignment_invalid`), then the stop FOR SHARE (on that route
  else 422, active else `assignment_invalid`) — a left student's stops only need the right route/campus/direction;
  left_on defaults to today, at most today (IST). Portal `/students` list + form with route/stop pickers. Photo
  upload waits for a files endpoint
- [x] M2.2a Route edits vs students: `PATCH /school/routes/{id}` moving the route to another campus, flipping its
  direction or switching it off while active students are on it → 409 `route_in_use` (like `stop_in_use`; the
  student assignment already locks the route FOR SHARE, so the check serialises with it)
- [x] M2.3 Guardians + pickup permissions: `GET/PUT /school/students/{id}/guardians` (0–6, by mobile: new → guardian
  made, known → linked as stored; left out → link `is_active` false, no DELETE; one primary per student, partial
  unique index; `can_pickup`), `GET/PATCH /school/guardians[/{id}]` (campus user: guardians linked to their campus's
  students; version → 409 `guardian_changed`; new mobile / app off ends their sessions). Parent-scope queries read
  active links only. Portal: guardians on the student form + `/guardians` list/edit
- [x] M2.3b Known mobile, other name: `PUT …/students/{id}/guardians` → 409 `guardian_exists` (stored name in the
  message) unless `link_existing: true`, when a known mobile not yet linked to the student comes with a different name;
  portal asks and resends. The M9.2 import goes through the same rule
- [x] M2.3a Invites: `POST /school/guardians/{id}/invite` → DLT invite SMS through the worker (`notifications.event`
  gains `invite`, dedupe per guardian per day) + `{path}`; link carries the **school code** only
  (`/i/<school code>`, no per-guardian token); public portal page `/i/:code` (school code + store links; nginx `/`
  already serves the portal)
- [x] M2.3c Printable school QR (`/i/<school code>`) in the portal (`/guardians/qr`, lazy chunk, `qrcode-generator`)
- [x] M2.4 RFID cards issue/revoke (desk reader via USB HID in the portal, or type UID), roster versioning per unit:
  `POST/DELETE /school/students/{id}/card` (hex 8/14/20 after dropping separators — 24/32 EPC since M8R.5 — else 422 `uid_invalid`; one current
  card per student, a new uid replaces it; uid taken in the school → 409 `card_in_use`; left → 409 `student_left`;
  revoke with reason, no DELETE); `GET /school/students/{id}` carries `card`. Roster version per bus in
  `vehicle_rosters` (migration 00012; global `roster_ver_seq`, upserted in vehicle id order), bumped in the same tx
  by card issue/revoke, a carded student's name/routes/status/transport edit and a route's vehicle change or on/off
  (a side table, so route saves' vehicle FOR SHARE → route lock order can't deadlock with student saves). A leaver
  keeps their card (off the rosters). Portal: Card panel per student (focused UID box for the desk reader). The
  roster query and publishing are M3.5
- [x] M2.5 Daily trip creation job; holidays list (+ per-school weekdays; regular routes only, half-day/activity → M2.6)
- [x] M2.6 Trips page: list/detail, cancel with reason, add a trip by hand for a `half_day`/`activity` route (or a
  regular one on a half day) — needed before a school's first half day (docs/05 §1)
- [x] M2.6a Trip cancelled → queue `trip_cancelled` for the riders' guardians (Trips page cancel and holiday cancel, same
  tx, once per guardian per trip; migration 00014; a cancel ticked "replaced" queues nothing). Sending is M4.4. Open: half-day/activity routes have no riders
  of their own (students carry one to/from route), so their cancels reach nobody — decide how riders map to them

### M3 — Ingest and simulator (3 d)
- [x] M3.1 Embedded MQTT broker (mochi): TLS with cert reload, auth hook (argon2 semaphore, unknown-uid fast reject), ACL hook, limits **[opus] [review]**
  (`internal/ingest`; the pipeline plugs in as `ingest.Sink`, called before the PUBACK. Open: sessions and retained
  messages live in memory only, so a restart drops them; units resubscribe on every connect)
  - [x] M3.2: the Last Will skips `ingest.Sink`; record the offline status from `OnDisconnect` (hook in `internal/ingest/hook.go`)
  - [ ] mochi checks `MaximumClients` before auth, so at the cap a unit's reconnect is refused until its old
    connection drops; revisit if a deployment nears `MQTT_MAX_UNITS`
  - [ ] Review follow-ups (minor): refund the backoff on the "stored secret hash is unusable" path too; `Backoff.Refund`
    leaves a longer wait set by the refunded try when `fails` was already ≥ Free (keep the previous `until`; test it);
    claim the backoff only after `bus_units` finds the uid, so random unknown uids can't fill the table to `MaxKeys`;
    `listener.Close` should close the socket before disconnecting clients (shutdown only)
- [x] M3.2 Pipeline: validate v1 schema (`platform/protocol`), positions into partitions, live map + `NOTIFY`, `vehicle_live` every 30 s, status → `bus_units` **[review]**
  (`internal/ingest/pipeline.go` is the broker's Sink. Positions keyed (unit, at, seq), so a resend is a no-op; fixes
  with no partition, > 5 min ahead or without la/lo are skipped; trip_id = the bus's started trip, cached 30 s.
  `NOTIFY sf_live` in the write tx, payload `internal/shared/live.Notice`; vehicle_live + last_seen_at flushed every
  30 s. Refused messages → `unit_rejects` raw (migration 00015) then PUBACK, ≤ 60/unit/h else no PUBACK. Offline from
  `OnDisconnect` via `ingest.Presence`, skipped on take-over, shutdown, or if the unit was heard after it.)
  - [x] via `/device-protocol`: `did` + topics take `SB-[0-9A-F]{6}` and `photo/{seq}` (schema, examples, docs/13 §7
    exception). No firmware codec or simulator exists yet: M3.3 / M3.6 must use `SB-` uppercase ids from the start
  - [x] M3.4: valid `evs` of other kinds are acknowledged but **not stored** yet. Since M3.3 a valid batch holding a
    TAP/SOS/SOS_CLEAR/TRIP_* event is parked whole in `unit_rejects` (reason `pending_events`, positions included,
    ≤ 200/unit/h) — M3.4 must store events **and** replay those rows (and older `invalid` TAP rows) with `replayed_at`,
    through the same bounds as live ingest (allocated_at/installed_at) and partition handling, so no tap is lost
    (invariant 5). A lost PUBACK parks a batch twice: the replay must be idempotent (`source_key` / positions key).
    Positions of parked batches reach the live map only on replay (accepted for M3.3)
  - [x] M3.4: photos are acknowledged and discarded today; store the file before the PUBACK
  - [x] M3.7: purge `unit_rejects` (all reasons, `pending_events` included: they hold positions and card uids) with
    the position retention (invariant 6); also when a unit leaves its school
    (stock/reallocation): the table has no tenant_id (platform-only), so the unit's rows would otherwise follow it
  - [x] partitions: ingest runs `ensure_position_partitions(7)` at start and hourly (a minute after a failure); a fix
    from the last 48 h with no partition withholds the PUBACK instead of being skipped. M3.7 still adds the dropping
    job (and may own ensuring)
  - [x] replayed journals: fixes before `bus_units.allocated_at` refused, before `installed_at` stored without bus or
    trip (migration 00016; docs/05 §13)
  - [x] M6.3 acceptance (done: `AdminAllocateUnit` / `AdminInstallUnit` stamp them in the status change): **every** (re)allocation sets `allocated_at = now()` and every install or bus move sets
    `installed_at = now()`, in the same statement that changes status/tenant/vehicle (the CHECKs only require them
    to be non-null — a reused unit keeping the old cutoff would let its journal through). M7.5: wipe the journal at
    re-provisioning; replaying `unit_rejects` (M3.3/M3.4) must apply the same bounds
  - [x] M3.5: a unit reallocated (other bus/school, repair) while connected keeps its CONNECT snapshot until it
    reconnects; positions already follow `bus_units` (unit in another school → nothing stored), but the live map
    doesn't. Disconnect the unit when its allocation changes
  - [x] M3.7 offline detector: the ingest live map starts empty, so after a restart a unit that disconnects before
    its first fix leaves `vehicle_live.online` true until the detector runs
  - [x] M4.1: the api's `LISTEN sf_live` map (warm start from `vehicle_live`); ingest only sends the notices
- [x] M3.3 Protocol additions (TAP, SOS, TRIP_*, photo topic, roster/trip config) via `/device-protocol` **[review]**
  (v1 additive: event kinds TAP/SOS/SOS_CLEAR/TRIP_START/TRIP_END with per-kind `d`; config `school`, `routes`,
  `roster`, `tap`, retained `trip`; commands TRIP_START/TRIP_END/SOS_CLEAR; status `rdr`, `cam`, `roster`, `trip`.
  Go types + examples; firmware `src/logic/codec.h` writes the events and reads roster/tap/trip, host-tested against
  the examples. Ingest parks school-event batches (migration 00017 `pending_events`).)
  - [x] M3.5: build `config.v1` from `protocol.Config` (validate before publishing; names cut to 15 chars, ≤ 128 cards)
  - [x] M3.6: the simulator sends exactly what `testdata/examples/telemetry.v1.tap.json` / `.sos.json` show
  - [x] M4.2b: firmware reads `routes[].geo` (codec decodes `routes[]` id/trip/start/geo into fixed arrays)
- [x] M3.4 TAP handling: server-side direction, boarding + photo file + notifications in one tx; unknown card alert **[opus] [review]**
  (`internal/ingest/events*.go`, `queries/platform/taps.sql`, migration 00018: `unit_events` (every event once per
  `<uid>:<seq>`, school SELECT only), `files.source_key`, `alerts.photo_file_id`, `rfid_cards_uid`. One tx per
  batch's events: TAP → board/alight/duplicate by the server (`MinRideS` 90 s after a board or an alight) + one
  `boarded`/`alighted` push per linked guardian, or `unknown_card` alert; SOS → critical alert. Photos (JPEG ≤ 60 KB)
  written under `FILES_DIR` + `files` before the PUBACK, attached to the tap whichever comes first. Parked
  `pending_events` / `invalid` telemetry rows replayed at ingest start.)
  - [x] M4.2a: taps stored as `no_trip` (no trip on the bus at their time — driver forgot to start, or the unit's
    TRIP_START isn't processed yet) make no boarding and no parent notice. When a trip starts (any source), re-run
    that bus's `no_trip` taps of the day that fall inside the trip through the same tap logic
  - [x] M4.2a: unit `TRIP_START`/`TRIP_END` are stored only; until M4.2 starts the server trip from them, taps on a
    trip started only at the unit are `no_trip` (the re-check above picks them up)
  - [x] M4.5: SOS raises the alert only; staff pushes, siren, repeat until ack; SOS_CLEAR resolves nothing yet
    (done in M4.5: SOS_CLEAR records `cleared_at`, resolves nothing — human decision 2026-12-16)
  - [x] M5.2: manual marks take the same per-student lock (`LockStudentTaps`, key space 1) and the same
    board/alight/duplicate rule as taps (done: `locks.StudentBoardings`, `locks.MinRideS`, shared with ingest)
  - [x] M6.3 (done, human decision 2026-12-18: migration 00031 — FK on `bus_units (id)` + trigger `unit_of_row_tenant`; named exemption in the isolation suite): `boardings.unit_id` and `trips.unit_id` reference `bus_units (tenant_id, id)`: a unit with boardings
    or trips can't be moved to another school (FK error on the tenant change). Decide before allocation changes ship:
    drop those FKs like `unit_events.unit_id` (invariant 4 forbids a non-composite one), or keep a per-school unit
    record (human decision)
  - [x] M3.6: simulator scenario for the tap path (board, duplicate, alight, unknown card + photo, SOS) checking
    boardings, notices and alerts
  - [x] M3.7: purge `unit_events` with the raw positions (they hold card uids) and expired photo files (row + file);
    held photos (`unit_rejects` `pending_tap`, children's photos whose TAP never became the school's) with them
  - [ ] Review follow-ups (minor): taps of one batch take per-student advisory locks in batch order — two batches
    with students A,B / B,A can deadlock (Postgres aborts one, no PUBACK, the unit resends); sort by student if seen.
    A late-replayed older tap is decided only against boardings before it. ~7 queries per tap: cache the trip per
    batch if bursts hurt. Photo↔tap attach relies on the per-unit mutex (one ingest process; revisit if ingest is
    ever scaled out). `unit_rejects` `before_allocation` rows are written again on a resend (purged by M3.7)
  - [ ] Replayed batches stamp no trip on their positions (they are old; the bus's current trip would be wrong) —
    the trip-path builder (M4.2b) should take trip times, not the stamp
- [x] M3.5 Config publisher (retained): roster + routes + tap settings per unit when data changes; commands queue (`unit_commands`)
  (`internal/ingest/downlink*.go`, `queries/platform/downlink.sql`, migration 00020: `bus_units.cfg_ver/cfg_hash`,
  `unit_commands_open`. Ingest rebuilds every unit's config every 10 s and at start, cfgVer moves with the hash only;
  published retained on the config topic(s) the unit subscribed to, whatever `{tk}`, stale ones cleared; a unit whose
  allocation changed is disconnected. Commands: `ingest.EnqueueCommand` (exp required), sent while connected as
  `c<id>`, acks recorded for the unit's own command only, expired never sent.)
  - [x] also publish every allocated/installed unit's config **when ingest starts**: the broker's retained store is in
    memory, so after a restart or deploy a unit that connects would otherwise get no roster until its school's data
    changes
  - [x] **M4.2 decide first (human):** (decided: ingest queues the command, woken by NOTIFY `sf_trips`) the app (sf_app) can't write `unit_commands` (deliberately not granted), so a
    driver's trip start can't queue TRIP_START yet: a narrow grant/SECURITY DEFINER function (ADR), or ingest queues
    the command when it sees the trip start (it already puts the trip in the config). Either way commands wait for
    the next 10 s downlink tick — add a wake-up (NOTIFY) if that is too slow
  - [ ] M4.x / firmware: subscribe to `config` and `cmd` on every connect with the held `{tk}`; take `config.tk` for
    later connects (docs/13 §2). The M3.6 simulator does the same
  - [ ] Portal: warn when a bus's roster exceeds 128 cards (its unit's config is then not published; only logged)
  - [x] Security review: `{tk}` is free-form and every config topic got a retained copy, so a unit could grow the
    broker's retained store by subscribing under many `{tk}`. A session now holds `_pool` + one school `{tk}` per
    channel (a new school `{tk}` replaces the previous, so a reallocated unit's persistent session follows it), ≤ 2 per
    SUBSCRIBE, and a subscribe clears the unit's retained config on topics its session no longer holds (docs/13 §2)
  - [ ] Review follow-ups (minor): each tick reads every unit's config data (5 queries) — fine for Phase 1; switch to
    change detection (roster ver / version columns) if units reach thousands
- [x] M3.6 Simulator (port Previa Fleet `tools/simulator`): virtual buses follow route polylines, tap roster cards, SOS, power cut, offline replay; `make sim` **[review]**
  (own module `tools/simulator`, no new dependency: MQTT client on mochi's packet codec, JSON scenarios. Each run
  seeds two new demo schools (local DB only, sf_platform; refuses a live school), the unit takes its roster and trip
  from the retained config and `config.tk`, publishes schema-checked v1 batches/photos/birth, drops and replays its
  journal; checks boardings, pushes per (boarding, guardian), TAP results, alerts, photos, no seq gap, vehicle_live.
  Scenarios `morning-route`, `offline-replay`; units retired when a run ends. Skill `/simulate`.)
  - [ ] Review follow-ups (minor): time is compressed, so no scenario waits for offline detection (add one with a
    real wait for M3.7's detector / M4.3 power alerts); a run started just after 00:00 UTC falls in yesterday's
    positions partition (start later or ensure yesterday); the isolation check can't fail with one unit per school —
    add a scenario where a unit publishes under another school's `{tk}`; checks assume the pipeline stores before the
    PUBACK (add a bounded retry if any step goes async); `mqttc` drops broker publishes when its 64-slot inbox is full
    (fine for config; read `cmd` before scenarios use commands); no host tests for `mqttc` / `check` (the live runs
    cover them)
- [x] M3.7 Partition jobs (ensure ahead, drop old), photo/position retention, unit-offline detector
  (`internal/worker/retention.go`, `queries/platform/retention.sql`, no migration. Worker, at start and hourly:
  ensures partitions; drops daily partitions older than the **longest** school `position_retention_days` and deletes
  each school's own older positions and `unit_events` (human decision: per-school retention honoured exactly, row
  deletes only for the days between; one statement per table with each school's cutoff, so the cost doesn't grow
  with the number of schools); expired files (and boarding photos past the school's **current**
  `photo_retention_days`) removed from disk under an `os.Root`, then `deleted_at` set; `unit_rejects` kept no longer
  than the unit's school keeps positions (`pending_tap`: photos), and dropped once the unit is in stock/retired or
  for rows received before its `allocated_at`. Ingest, every minute from 3 min after start: buses shown online whose
  installed unit has no open connection go offline (NOTIFY + live map). The worker already mounts FILES_DIR through
  the compose anchor. Tests: host (keep days, cutoff, file removal outside the root refused, files dir), broker
  (grace, closed connections), pipeline (live map follows), two-school integration run 10 days ahead)
  - [ ] Follow-ups: a unit reconnecting after a restart turns its bus online only with its next fix (the birth status
    has no position and the live map starts empty — idle reports come every 2 min). The files purge scans a school's
    live files hourly (no index on created_at for the shortened-retention branch); add one if `files` grows large.
    `unit_events` purge uses the unit's `at` (device clock), like positions

### M4 — Live, ETA, alerts, notifications (2 d)
- [x] M4.1 Live board (portal) + `/parent/live` + `/crew/trips/{id}/live` from memory
  (`internal/shared/live.Map` fed by `db.Tenants.Listen` on one sf_app connection, `app.Runtime.API`; each school
  warmed from `vehicle_live` by its first live request in its own RLS tx; `internal/tenant/live`, `queries/tenant/live.sql`;
  portal `/live` (map + list, 10 s); parents see only fixes taken since the trip started; depguard RLS rule now also
  covers `internal/parent` and `internal/driver`)
  - [ ] Follow-ups: **decide (human):** `tenant_settings.parent_sees_live_only_on_trip` is read by nothing now (the
    unused `LiveForRoute` query went) — honour it (parents see the route's bus between trips when off) or drop the
    column; the API always applies docs/07 S2. Nullable object fields (`position`, `trip`, `next_stop`, also
    `Trip.driver`) aren't marked nullable in the generated TS (huma); no query-budget harness exists yet (each live
    endpoint is one scope query + one warm query per school per LISTEN). The listener holds one sf_app connection
    out of `DB_MAX_CONNS`
- [x] M4.2a Trip start/end: driver app (inspection, start, end) + school override, unit TRIP_START/TRIP_END, nightly auto-end, no_trip re-check, TRIP_* commands **[review]**
  (human decisions 2026-12-08: split M4.2 into a/b; ingest queues the unit's command (no sf_app grant); driver only;
  inspection built now, gate = passed or school override, unit start never gated; one running trip per bus, an app
  start on a busy bus asks first then ends the old one; worker ends trips left running; no_trip taps from 30 min
  before the planned start are taken by a late start. `internal/driver/trips`, `internal/tenant/trips` override,
  `internal/ingest/events_trips.go` + `trips_follow.go` (NOTIFY `sf_trips` on one platform LISTEN, broker `Wake`),
  `worker.TripPlanner.EndStale`, `queries/{tenant/crew_trips,platform/trip_events}.sql`, migration 00021
  (`trips.ended_by`, `inspection_override_*`, `trips_one_running`, `trips_ended`, unit_events results, `unit_events_no_trip`,
  `unit_commands_trip`); simulator `unit_start` + scenario `unit-trip`.)
  - [x] **M4.2b decide first (human, `/device-protocol`):** (decided 2026-12-08: additive `routes[].trip`, set by the
    config publisher; the simulator's `unit_start` takes it from the config) the unit's own `TRIP_START` (button, `geo`) must carry
    the trip id, but the config holds only the *running* trip — a unit can't know today's scheduled trip id. Additive
    v1 option: `routes[].trip` = the route's trip today (scheduled/started), set by the config publisher; or let the
    server take a TRIP_START with the route id instead. The simulator's `unit_start` takes the id from its seed.
  - [ ] Follow-ups (minor): `trip_running` names the running trip only in its message (no structured fields for the
    app); a TRIP_END is queued for a trip the unit never got TRIP_START for if it started and ended within one
    follow-up round (harmless: the unit ignores it); no host test drives the broker's `Wake` (integration and the
    simulator cover it); a re-checked tap is decided only against boardings before it (as M3.4's replay); `/crew/today`
    (the driver's trip list) is done in M5.2; startup logs a harmless `ensure position partitions` race (worker and
    ingest both create the day ahead — pre-existing). Review: no test races two starts on one bus (the advisory lock
    serialises them) nor replays a stale unit TRIP_START after the bus's newer trip (handled: ignored); a unit's
    own start that ends the bus's previous trip still gets that trip's TRIP_END (the unit ignores it, docs/13 §5)
- [x] M4.2b trip_stops arrival/departure, learned offsets, ETA (`next_stop`, `eta_my_stop`), firmware reads `routes[].geo` **[review]**
  (human decisions 2026-12-08: additive `config.routes[].trip` — the route's trip running, else today's scheduled
  (`ConfigRouteTrips`; the simulator's `unit_start` takes it); "approaching" push → M4.4 and `delay` alert → M4.3;
  after the commit, confirmed: ETA counted from the arrival at the last stop reached (never before now) instead of
  "now +", and stops matched in route order (3-stop look-ahead) plus a time gate — a stop further on counts once the
  trip has run half its offset, so a detour doesn't end detection.
  `internal/ingest/stops.go` (per-bus detector on the running trip's fixes: segment interpolation, exit margin
  +30 m, route order with a 3-stop look-ahead; kept only once the batch is stored; `UpsertTripStops` in the
  positions' tx), a unit TRIP_START/END refreshes the bus's cached trip, trip follow-up `MarkSkippedStops` (trips
  completed since its last round), worker `LearnOffsets` nightly (median of the last 10 arrivals, 60 days, NULL
  until 3), `internal/shared/eta` + `TripEtaStops` for `/parent/live` and `/crew/trips/{id}/live`;
  `queries/platform/trip_stops.sql`, no migration. Firmware codec `routes[]` + `CONFIG_ARENA_BYTES`; simulator
  checks `trip_stops` per school.)
  - [ ] Follow-ups: **measure the config arena on the board** — the largest config (16 routes × 64 stops + 128 cards)
    takes ~116 KB of ArduinoJson arena on the 64-bit host test and the decoded `UnitConfig` is ~16 KB (twice with the
    scratch copy): put both in PSRAM, or cap stops per route lower (Phase 1 routes have ≤ 25), before the config task
    runs on hardware. `vehicle_live.next_stop_id` / `eta_next_at` are still unwritten (the API computes ETA per
    request; M4.3's delay alert may write them). Stops edited during a trip reach detection with the next trip.
    The batch carrying a unit's TRIP_START stores its own fixes without the trip (the next batch has it). Learned
    offsets are measured from `started_at`, so an app start at the depot shifts every stop (fine while consistent).
    The config changes (cfgVer) at midnight IST and at every trip start/end now (routes[].trip). Review limits
    accepted for Phase 1 (docs/05 §5): late out-of-order journal fixes aren't examined for stops (such a stop ends
    up skipped); a restart mid-dwell records the departure at the arrival time. No DB-backed test of a detector
    rebuilt after an ingest restart (host test covers the rebuild).
- [x] M4.3a Alerts from fixes and unit events: overspeed, route deviation, power cut, tamper; staff push rows for high/critical **[review]**
  (human decisions 2026-12-08, M4.3 split into a/b: an alert whose condition clears **stays open** until staff
  resolve it — the clear time goes into its details; `TAMPER` alerts any time the unit is on a bus, `POWER_CUT`
  only in a trip window (planned start −30 min … the trip's end), else stored only; route deviation is checked
  from the trip's start — a start at a depot off the route alerts after 2 min — and only against the route's stored
  road path (none → no check, after review). For M4.3b: one `delay` alert per trip (details follow the latest
  stop) + a parent `delay` row once per trip per stop per guardian of a child using it.
  `internal/ingest/alerts.go` (per-bus episodes in the positions' tx, resumed after a restart), `alerts_store.go`
  (`unitAlarm`), `queries/platform/alerts.sql`, `maps.DecodePolyline`, migration 00022 (`notifications.event`
  `alert`, staff rows by campus); simulator `detour` waypoints + scenario `alerts-route`; `offline-replay` now
  expects its `power_cut` alert.)
  - [ ] Follow-ups (review, minor): a flapping tamper switch or power connector raises an alert + staff pushes per
    event (dedupe per bus and kind within ~10 min, or fold repeats into the open alert); `OpenEpisodeAlert` /
    `PowerRestored` scan the bus's alert history (add `(tenant_id, vehicle_id, kind, at DESC)` if volume grows);
    a trip whose route isn't found is looked up again every batch; a `POWER_RESTORE` stored before its `POWER_CUT`
    (out-of-order batches) leaves `restored_at` unset; ingest's 30 s fix cadence can't confirm a 20 s overspeed
    from fewer than two fixes over the limit.
- [x] M4.3b Alerts from time and trip end: late start, delay (+ parent rows), unit offline, not dropped; staff push for
  `inspection_failed` **[review]**
  (human decisions 2026-12-16: delay plan = planned start + offset (learned, else planned); unit offline from the
  planned start (or the start) to the trip's end, a never-started trip capped at planned + 2 h or another trip of the
  bus starting; `inspection_failed` pushes staff again on each reopen; `not_dropped` pushes owner/admin/transport
  manager as every high alert; `late_start` is **high** (staff pushed — a bus that never leaves the depot reached no
  phone); `unit_offline` is high on a started trip (staff pushed: delay isn't judged while the unit is silent —
  decided after the commit). Worker `AlertClock` every minute (`internal/worker/alerts.go`: `late_start`, `unit_offline`, `delay` with
  `internal/shared/eta` + parent `delay` rows, judged only while the bus's live position is < 2 min old); ingest trip
  follow-up raises `not_dropped`; tenant `QueueInspectionStaffPush`; migration 00023 (`trips_scheduled_day`). Fixed
  on the way: the trip follow-up's cursor missed a unit's TRIP_END that came in late (ended_at = the event's time) —
  M4.2b's skipped stops too; it now rescans the last 36 h once a minute. Simulator: scenario `not-dropped`, units
  seeded `last_seen_at` = now, the run waits for ingest's alerts.)
  - [ ] Follow-ups: a trip started well after plan sends every rider's guardian "running ~N min late" at once (with
    `late_start`), as decided; a tap replayed after a from-school trip ended doesn't undo its `not_dropped` (staff
    check); `vehicle_live.next_stop_id` / `eta_next_at` still unwritten; the time checks run on fixed thresholds
    (10 min late start/offline) — no per-school setting; `make lint`'s biome and `fw-test` failed locally on
    environment issues (biome native binary missing, Python 3.15) — not code.
- [x] M4.4 Worker: FCM HTTP v1 sender (service account), dedupe, backoff, token cleanup, language templates en/gu/hi **[review]** — **decide first (human):** iOS rows in `push_tokens` hold the raw **APNs** device token (`expo-notifications` `getDevicePushTokenAsync`), which FCM can't deliver to — either add the Firebase iOS messaging SDK to the app so iOS registers an FCM token (new dependency → `/add-dependency`, ADR A10 note), or send iOS via APNs HTTP/2 directly with the `.p8` key (second sender path, changes A10). Push only to tokens whose session is live (M1.3a). Also sends the `trip_cancelled` rows queued since M2.6a (en/gu/hi from `data`; SMS fallback / skip for guardians without the app).
  (human decisions 2026-12-16: iOS registers an **FCM** token — the app adds the Firebase iOS messaging SDK in M5.3
  via `/add-dependency`, so FCM HTTP v1 stays the one sender path (A10); the OAuth2 token is a service-account JWT
  signed with the standard library, no `x/oauth2`; trip_started / arrived_school → M4.4b. After review: the 1.5 km
  "approaching" rule counts for the next stop not reached only; an auth/config failure of the sender reschedules
  without counting a try.)
  `internal/worker/fcm.go` (service-account JWT → access token cached ~55 min, v1 message: Android channel
  `trip`/`alerts`/`sos`, iOS time-sensitive for SOS only; UNREGISTERED / SENDER_ID_MISMATCH / INVALID_ARGUMENT on
  `message.token` → token invalid — a payload INVALID_ARGUMENT or a bare 404 never retires tokens; 401 drops the
  cached token; title/body cut to 200/1000), `push.go` (`PushWorker`: claim with a lease + SKIP LOCKED, send to every token
  of the recipient's live app sessions — not revoked/expired/read-only — sent once any device has it, backoff
  30 s → 2 min → 10 min, failed on the 4th try, skipped with a reason when there is no live token or the app is off),
  `push_text.go` (gu/hi from `data` for boarded/alighted/delay/approaching/trip_cancelled, English otherwise,
  "(delayed update)" after 10 min; data payload = screen + ids only); "approaching" rows from `AlertClock` (ETA within
  `approach_minutes` or 1.5 km, once per trip/stop/guardian, `notify_approach`, absent children skipped;
  `DelayTripStops` carries the bus and stop positions). Worker reads the service-account file at its own start only.
  Tests: host (FCM against a fake Google token + FCM server: JWT signature/claims, token cache, error mapping, no
  token in errors; rendering per language; data allow-list; ApproachStops), two-school integration (live tokens only,
  language, staff English, skips, dead token, retry/fail, approaching once and per school setting).
  - [ ] Follow-ups: the SMS fallback for push events needs DLT templates (none yet: such rows are skipped with the
    reason); the Gujarati and Hindi texts want a native speaker's check; no simulator scenario expects an
    'approaching' row (worker-timed; the integration test drives `AlertClock`); a push queued long ago is still sent
    (with "(delayed update)") — no expiry per event; staff pushes stay English (users have no language); settled
    push rows are never purged. Review (recorded): a guardian unlinked from the child after a row was queued still
    gets it (the link isn't re-checked at send); the visible push text carries the child's first name, bus and stop on
    the lock screen (docs/07 §3 allows first names); a bad service-account file stops the worker process at start
    (fail fast, like the other workers' setup errors).
- [x] M4.4b Queue `trip_started` (trip start; from-school: when the child boards) and `arrived_school` (to-school trip
  ends in the campus geofence) pushes (docs/05 §6) in the trip change's transaction **[review]**
  (human decisions 2026-12-16: from-school `trip_started` in the board's tx on a running trip, once per trip per
  guardian; to-school at the start to the riders not absent; `arrived_school` to the guardians of children who boarded
  (not voided), bus position = the unit event's lat/lon else the last fix in the 10 min before the end, the 00:30
  stale end sends nothing; time shown = the trip's end.) `QueueTripStarted`/`QueueArrivedSchool` (tenant, driver app
  start/end/auto-end), `…Platform` (unit TRIP_START/TRIP_END/auto-end), `QueueFromSchoolStarted` (TAP tx, re-check
  too); gu/hi texts in `push_text.go`; tests: host render, two-school integration (unit and app paths, absent, geofence
  in/out, from-school once, other school nothing); simulator `trip_pushes` expectation on unit-trip; docs/05 §6.
  - [ ] Follow-ups: ~~`make sim` unit-trip not run yet~~ (passes, run in M4.5); untested here: auto-end on a new start
    with its arrival, the last-fix fallback when TRIP_END has no position, a voided board, a repeated end; a unit
    TRIP_START that ends the running trip uses the new start's position for the old trip's arrival (review: a bus
    that starts elsewhere gives a false or missing arrival — pass no position?); a unit start replayed late still
    sends `trip_started` ("(delayed update)"); a from-school board of a child marked absent still sends it; no school
    setting for these two pushes; "reached school at" is the end time, not the geofence entry; gu/hi texts want a
    native speaker's check.
- [x] M4.5 SOS end to end (unit + app) with siren on the portal and repeat until ack **[review]**
  (human decisions 2026-12-16: a unit's `SOS_CLEAR` records `cleared_at`/`cleared_by` and the alert keeps ringing
  until a human acknowledges; the admin's `SOS_CLEAR` command → M6.1; app SOS by the trip's driver or attendant on a
  trip dated today or still running; repeats every minute until acknowledged, no cap.) Ingest's unit SOS queues the
  first round of urgent `sos` staff pushes in the event tx (`QueueSOSPush`); worker `AlertClock` repeats them
  (`QueueSOSRepeats`, rounds in `details.pushed_at`/`pushes`, dedupe `sos:<alert>:<user>:<round>`, migration 00024
  `alerts_sos_open`); `POST /crew/sos` (Idempotency-Key; phone position else the bus's last fix); `GET
  /school/alerts/sos` + `POST /school/alerts/{id}/acknowledge` (live, campus scope); portal full-screen siren (Web
  Audio) on every screen. The app's SOS button itself is M5.2 (screen is a stub). Tests: two-school integration
  (unit + app, scope, repeats, clear, ack, retry, refusals); simulator morning-route `sos` expectation (seed adds a
  non-login owner); `make sim` morning-route and unit-trip pass. docs/04, 05 §7, 13, schema.sql.
  - [ ] **Decide before the first school:** staff (owner/admin/transport manager) can't sign in to the app, so every
    staff push — SOS and other alerts — is skipped "no live push token"; the portal siren in an open tab is the only
    alarm. SOS SMS/voice fallback to staff (DLT template) or staff app sign-in (M5)?
  - [ ] Follow-ups (review, minor): no limit on app SOS alerts per user (each new Idempotency-Key raises another,
    repeating forever — reuse the user's open SOS on the same trip, or rate-limit?); `QueueSOSRepeats` ignores the
    school's status (a suspended/archived school's open SOS keeps queueing) and, while staff pushes are skipped, each
    open SOS writes staff × 1440 skipped rows a day — purge skipped `sos` rows with retention; a unit SOS replayed
    late pushes at once with its old time in the body and no "(delayed update)" note; Biome's native binary is
    missing in `frontend/` and `mobile/` node_modules here (portal/app lint not run; `tsc` passes).

### M5 — Mobile app (3 d, lane 2 from M1)
- [x] M5.1 Parent: home, child, live map (react-native-maps, Google), ETA, trip timeline, notifications, absence, requests, settings, language
  (split 2026-12-17, human decision: a = read API, b = write API, c = screens; settings = language only in Phase 1,
  per-parent notification toggles are open question V16; absence cutoffs fixed at 06:00 / 12:00 IST)
  - [x] M5.1a Parent read API: `GET /parent/home`, `/parent/children/{id}`, `/parent/trips/{id}`,
    `/parent/boardings/{id}/photo`, `/parent/notifications` — guardian scope, two-school tests, `make gen-api`
  - [x] M5.1b Parent write API: `POST`/`DELETE /parent/absences` (cutoffs), `GET`/`POST /parent/requests`,
    `PATCH /parent/settings` (language) — audited, two-school tests; **announcement reads on the server** (human
    decision 2026-12-17, replaces M5.1a's 7-day window + app-side read marks): new tenant table of
    (guardian, announcement) reads, a mark-read endpoint, `GET /parent/home` returns the announcements I haven't
    read (scope as now: school-wide or a campus/route of one of my active children), same on every phone
    (docs/04 to update with it). Confirmed 2026-12-17 (human): trip timeline limited to the last 14 days; a photo
    with no `expires_at` counts as kept. Done: `internal/parent/actions`, migration 00026 (`announcement_reads`,
    `requests_one_open`); human decisions 2026-12-17: absences today (before the cutoff) up to 30 days ahead, cancel
    under the same cutoff, no overlap (409 `absence_exists`), `absence_ack` (en/gu/hi) to every active guardian of
    the child; requests typed per kind, one open per child per kind, every guardian of the child sees the child's
    requests (`sent_by`); unread announcements of the last 30 days, per-item mark-read; walker knows `announcement`
  - [ ] Follow-ups (M5.1b): the gu/hi `absence_ack` wording wants a native speaker's check; staff aren't told of a new
    parent request (portal inbox M6.1 only) — push/alert to the campus's transport manager?; cancelling an absence
    sends no push to the co-guardians
  - [x] M5.1c Parent screens: home, child, live map + ETA, trip timeline, notifications, absence, requests,
    settings/language (en/gu/hi), focus-aware 10 s polling on live only. Done: `app/(parent)/*` (tabs + hidden
    `child/[id]`, `trip/[id]`, `absence`, `requests`, `request-new`), hooks `src/api/parent.ts` (writes update the
    cache), `src/parent/` (IST format, polyline decode, deep links, request details, `useScreenActive`) with jest
    tests, `src/ui/kit.tsx`; language reactive (`useLang`, screens re-keyed); human decision 2026-12-17:
    `GET /parent/home` returns my `language` (two-school integration check), the app applies it on load; a phone in
    gu/hi whose saved language differs gets a one-time Home card ("Use ગુજરાતી for the app and notifications?" →
    `PATCH /parent/settings`, or keep), once per install, an English phone never overrides a saved gu/hi; stop-change
    picker: new `GET /parent/children/{id}/stops` (the set `POST /parent/requests` accepts; scope-walked, two-school
    test), the form sends `stop_id`, the note stays for a stop not listed
  - [ ] Follow-ups (M5.1c): not run on a device/emulator yet (Maps keys are EAS placeholders); gu/hi UI strings want
    a native speaker's check; Biome's native binary is still missing in `mobile/` and `frontend/` (app lint not run)
- [x] M5.2 Driver/attendant: today, inspection, start/end, stop list with students, manual mark + QR fallback, SOS, incidents with photos
  (one session, human decision 2026-12-17; also: the server decides board/alight/duplicate — the app sends no `kind`;
  marks only for the running trip's roster, absent ones too, else 422 `not_on_roster`; manual board/alight pushes
  parents as a tap; incident photos stay ≤ 64 KB (S11, the app captures small) and expire with the school's
  `photo_retention_days` like boarding photos (invariant 6); an incident is recorded and audited only, no alert or
  push.) Done: `GET /crew/today` (`internal/driver/today`, three queries), `POST /crew/trips/{id}/boardings`
  (`internal/driver/marks`, Idempotency-Key, QR `<school code>:<admission no>`, stop from the phone's position),
  `POST /crew/incidents` (`internal/driver/incidents`, multipart, Idempotency-Key, files under FILES_DIR via
  `internal/shared/filestore`, shared with ingest); migration 00027 `incidents.source_key`; retention purges incident
  photos like boarding photos; two-school integration tests (`crew_app_integration_test.go`). App: `src/api/crew.ts`
  (writes patch the today cache), `src/driver/` (logic with jest tests, SOS button with confirm, camera sheet for QR
  and small photos, position only on a running trip), screens Home (SOS + trips), Trip (safety check, start with the
  `trip_running` confirm, end confirm, stops with each child's state, mark sheet, QR scan), Incidents; en/gu/hi strings;
  app.json camera/location texts. docs/04, 05 §3, 07 §3
  - [ ] Follow-ups (M5.2): not run on a device/emulator (QR scan, the ≤ 64 KB capture loop and RN multipart upload are
    unverified on real phones); student photo thumbnails for the crew (`has_photo` only — no crew photo endpoint yet);
    gu/hi crew strings want a native speaker's check; no test races a manual mark against a unit tap (same lock key,
    covered by code path only); an incident photo is written to disk before the commit — a rolled-back request that is
    never retried leaves an orphan file (no row); the driver Messages and More tabs are still stubs; Biome's native
    binary is still missing in `mobile/` and `frontend/` (app lint not run)
- [x] M5.3 Push handling (foreground/background, deep links), secure storage, session expiry, offline banners — iOS
  registers an **FCM** token on iOS too (Firebase iOS messaging SDK via `/add-dependency`, M4.4 decision 2026-12-16;
  today it sends the APNs device token, which FCM refuses — the sender marks those invalid) and creates the Android
  channels `trip`, `alerts`, `sos` (docs/05 §6)
  (Done: `src/push/` — foreground banner without sound, channels created at start and renamed with the language, a
  tapped push opens the notifications list's `deepLink` screen once, for a signed-in parent only (signed out, crew or
  the PIN screen: dropped). iOS token via `@react-native-firebase/messaging` 26.4.2, linked on iOS only (docs/02 §2;
  human decision 2026-12-17: v26 + static frameworks, not v27). Secure storage, 401 → login and offline banners were
  already in place (M5.1c/M5.2). Not verifiable here — see M5.4.)
- [x] M5.4 EAS builds, internal testing tracks, store listings + privacy policy (accounts: docs/15 §2–§4; submission in M9.5)
  (Done in the repo: `mobile/eas.json` (`preview` internal APK + ad-hoc iOS, `production` AAB + IPA with remote build
  numbers, submit to Play internal as a draft / TestFlight); `mobile/app.config.ts` takes the Firebase files and Maps
  keys from EAS environment variables (`GOOGLE_SERVICES_JSON`, `GOOGLE_SERVICE_INFO_PLIST`, `ANDROID_MAPS_API_KEY`,
  `IOS_MAPS_API_KEY`), and the placeholders are gone from `app.json`; Firebase files git-ignored; draft
  `/privacy.html` (from docs/07 §3) and `/support.html` as static portal files; `mobile/store/listing.md`: listing
  text (en; gu/hi short text only), screenshot list, Data safety / App privacy answers, release runbook.)
  - [ ] Follow-ups (M5.4) **[human]**: accounts R1–R5 (docs/15), then `eas init` and the runbook in
    `mobile/store/listing.md` §3; the first builds and the device checks listed there (carried from M5.3/M5.2:
    iOS Firebase 26 + static frameworks with the Google Maps pods, `trip`/`alerts`/`sos` channels, iOS FCM token
    accepted, pushes in the foreground/background, taps with the app closed, QR/photo/upload on real phones); the
    export-compliance answer (`ITSAppUsesNonExemptEncryption`, deliberately not set); contact mailbox for the
    policy and stores (`ops@` used, no `support@` in docs/15 §0); privacy page and answers through the lawyer
    review (docs/09 L1); gu/hi listing text from a native speaker; full gu/hi descriptions; the reviewer demo login
    (`DEMO_REVIEW_LOGIN`, docs/15 §8) is not built yet

### M6 — Portal (2 d, lane 2)
- [x] M6.1 Dashboard, live board, alerts inbox with ack/resolve, incidents, absences, requests, announcements
  (one session; human decisions 2026-12-17: approving a request records + pushes `request_update` to the child's
  guardians, the change itself is made by hand; announcements push `announcement` to the guardians in reach and are
  posted by the owner/admins only, school-wide only by an all-campus user; the portal's "clear SOS at the unit"
  marks the alert and ingest's trip follow-up queues `SOS_CLEAR` (expires 10 min after the request), it doesn't
  acknowledge; resolve from open/acknowledged with notes, incidents open → in progress → resolved with
  `from_status`.) Done: `GET /school/dashboard`, `GET /school/alerts` + `…/resolve` + `…/clear-unit`,
  `GET`/`PATCH /school/incidents`, `GET /school/absences`, `GET /school/requests` + approve/reject,
  `GET`/`POST /school/announcements`; migration 00028 (`request_update` event); gu/hi push text; app deep link
  `requests`; portal Dashboard, Alerts, Incidents, Absences, Requests, Announcements (live board was M4.1). Tests:
  two-school integration `TestPortalInbox` (scope by campus, refusals, pushes, audits, ingest queues SOS_CLEAR once),
  host tests (incident transitions, absence cursor, push text).
  - [ ] Follow-ups (M6.1): portal screens not yet checked in a browser at 1280/360 px; a stop-change request shows
    "New stop #id" (no stop name in its details); the gu/hi `request_update` wording wants a native speaker's check;
    staff still aren't pushed about a new parent request; dashboard/inbox don't poll (frontend rule) — Refresh
    button; incident photos aren't viewable in the portal yet
- [x] M6.2 Reports (CSV) and audit trail; students' data export for a parent request
- [x] M6.3 Admin: units — provision, allocate, install, replace, return, retire, commands, history (scope cut to units by the human 2026-12-18) **[review]**
  - checked in the browser 2026-12-18 (register, allocate, install, replace, ping, history; 1280 and 360 px). No simulator scenario for a mid-trip swap: covered by `TestAdminUnits` through the real endpoint (human decision 2026-12-18); the Rev R simulator (M8R) gets its own
- [-] M6.4 Admin: firmware releases (upload signed image, channel, rollout) **[review]** — waits for Rev R OTA and signing (M8R.24)
- [-] M6.5 Admin: subscriptions and invoices (draft/issue/paid/void, GST, numbering) **[review]** — set aside by the human 2026-12-18
- [-] M6.6 Admin: agents and commissions — not in Phase 1 (human decision 2026-12-18; docs/10 §5 kept for later)

### M7 — Firmware on the bench prototype (6 d, lane 3 from M0) **[hw]**
*(2026-12-18: the product is Rev R (docs/12 §0) — GNSS, camera, SOS buttons and the 13.56 MHz reader are gone; M7
tasks carry over only where they apply: journal, net/MQTT, OTA, logic tests. Rev R firmware is M8R.6 and M8R.21–M8R.25;
every M7 task is `[-]`.)*
- [-] M7.1 Bench bring-up of the Waveshare board (identify V1/V2 silkscreen, check ESP32-S3R8 marking) + reader + OLED + buttons; measure and fill `board_pins.h` HW_REV 0, including the modem UART/power pins Waveshare does not publish; publish the **free header pin table** in docs/12 §4 for the carrier designer (`/hw-bringup proto`) **[hw]** — superseded by Rev R (2026-12-18): no Waveshare bench; Rev R bring-up is M8R.21
- [-] M7.2 Drivers: modem/MQTT (TinyGSM, from Previa Fleet), GNSS, reader, camera, SD journal, buzzer/OLED **[hw]** — superseded: modem/MQTT carried into M8R.23; GNSS, 13.56 MHz reader, camera, SD and OLED dropped (A33)
- [-] M7.3 Logic: report policy, trip state, boarding ledger (exists), SOS latch, power states (docs/12 §3, SB-C1 SPEC §6) — host tests **[review]** — superseded: Rev R logic is M8R.6 (the tap ledger stays for the HW_REV 0–2 host tests)
- [-] M7.4 Net: backlog replay oldest-first, photos after telemetry, config/cmd handling, acks **[review]** — carried into M8R.23 with the backoff note below; Rev R sends no photos
  - back off before resending when a PUBACK doesn't come (the broker withholds it over the per-unit limit, 300
    publishes/min, or when the pipeline can't store), instead of resending at once
- [-] M7.5 OTA A/B + signature verify + rollback; installer CLI; provisioning image **[opus] [review] [hw]** — carried into M8R.24
- [-] M7.6 Soak test: 8 h on the bench with the simulator's server, forced power cuts and no-signal periods **[hw]** — carried into M8R.25

### M8R — Rev R: tapless UHF unit, position from the bus tracker, no SOS (human decisions 2026-12-18, the product)
Decisions: docs/02 A33, A34, A35; hardware: docs/12 §0; rules: docs/05 §3 and §7 "Rev R"; open questions: docs/09
V17–V37. First customer KSV: 32 units (30 buses + 2 spares), a 2-bus pilot first.
Order (replanned 2026-12-18; M11 staging comes first): the bench rig parts list (lead time), staff alerts in the app
and portal, admin trip start, then the protocol and server work that needs no board, then firmware logic on the host. The PCB supplier designs the board from the Rev R
sheets (docs/09 V27). Tasks that wait for a person, a vendor, a decision or a board
are `[-]` and name what they wait for — turn them into `[ ]` when it arrives. Most code from M2–M5 still assumes the
Rev B unit (taps, unit GPS, photos, SOS); M8R.10 only hid it in the UI. What happens to each piece:

| Rev B piece | Fate | Task |
|---|---|---|
| `TAP` event kind, server tap rule (docs/05 §3), firmware tap ledger `src/logic/boarding.*` | **Kept, dormant.** v1 is additive only, so `TAP` stays in the schema and ingest; no Rev R unit sends it; the tap simulator scenarios stay as v1 regression tests | — |
| Door events, cabin scans, empty-bus scans, server reconciliation | **New** | M8R.3, M8R.4, M8R.13 |
| Manual marks + QR in the crew app | **Kept, active**, under the same per-student lock and server decision as door/scan boardings | M8R.4 |
| Photo topic, boarding and unknown-card photos, `photo_on_tap` | **Kept behind a switch, off**; server default `photo_on_tap` false | M8R.11 |
| Unit GPS fixes (`telemetry.recs`) → `positions` / `vehicle_live` | **Kept**; Rev R sends none; the vendor feed fills the same tables | M8R.2 |
| Stop detection, ETA, "approaching", delay, overspeed, route deviation, `arrived_school` geofence | **Kept, idle** until vendor positions flow; parent views hidden (`features.live_location`: config `LIVE_LOCATION_ENABLED` + per-school `tenant_settings.live_location`) | M8R.2, M8R.11 |
| Bus online/offline and `unit_offline` (driven by fixes today) | **Replaced**: online from any unit message | M8R.12 |
| Unit `TRIP_START`/`TRIP_END` (`btn`, `geo`), nightly auto-end at the last moving fix | **Kept in v1, unused by Rev R.** Trips start from the driver app, the portal (admin) or automatically (docs/09 V21) | M8R.16, M8R.26 |
| SOS: unit event, `POST /crew/sos`, siren, repeats, `SOS_CLEAR`, push channel `sos` | **Kept behind `SOS_ENABLED`, off** (server 403; unit `SOS` stored `ignored`) | — |
| 13.56 MHz card ids (hex 8/14/20) and their desk reader | **Replaced** by UHF EPC ids; the old format stays valid (docs/09 V26) | M8R.3, M8R.5 |
| `status.cam`; reader health | `cam` absent on Rev R; reader, antenna and modem health added | M8R.3, M8R.12 |
| `not_dropped` alert at a from-school trip's end | **Kept** unless docs/09 V23 says otherwise | — |
| Staff alerts reach only an open portal tab (M4.5 open item) | **Replaced**: staff sign in to the app for pushes, and the portal shows notifications (docs/09 V25, A36) | M8R.27, M8R.28 |
| Firmware HW_REV 0–2 (`sb_proto`, `sb_c1`, `sb_r1`), their `board_pins.h` stubs, SD journal | **Retired**, kept as `#error` stubs and history; Rev R is a new `HW_REV` (A35) | M8R.21 |
| M7 bench, M8 SB-C1 and M10 SB-R1 tasks | **Retired** (`[-]`, history) | — |
| Stale skills and agents: `/simulate`; `/hw-design-review`, `/hw-bringup`, `hardware-bringup` agent; `/push-notifications`; `/release-firmware`, `/provision-unit` | **Updated by the task that changes the matching code** | M8R.4; M8R.17; M8R.13; M8R.24 |

- [x] M8R.10 Hide what Rev R doesn't have: boarding photos, unknown-card photo; **all SOS for every school** (done 2026-12-18: `SOS_ENABLED = false` in `frontend/src/lib/features.ts` and `mobile/src/features.ts` hides the crew-app button, the portal siren and "Clear SOS at the unit"; server endpoints kept, unused); until M8R.2 the parent live map, ETA / "approaching" pushes and stop names in "dropped"; docs/07 privacy notice update **[review]** (done 2026-12-18: `LIVE_LOCATION_ENABLED` / `BOARDING_PHOTOS_ENABLED` = false in `mobile/src/features.ts` hide the Tracking tab, "Track the bus", "away from a stop" and photo links; the trip view lists events as "On and off the bus"; the new-school wizard hides the tap-photo settings and sends `photo_on_tap: false`; the crew app sends no phone position with manual marks (else the server would match a stop name), and "tracking" pushes open the trip; no server change — without fixes no "approaching" push is queued and "dropped" falls back to the bus. Server still defaults `photo_on_tap` true: harmless, Rev R takes no photos)
- [-] M8R.1 KSV's tracker vendor (API for GPS expected soon): who, API docs and credentials, polling vs webhook, rate limits, stop data, latency; ask whether the tracker can forward our serial messages (docs/09 V17, V18) **[human]** — with Shubham (vendor talks); not a `/next` task
- [x] M8R.11 From the M8R.10 review: server-driven location/photo switches (one place, no app release to re-enable; server `photo_on_tap` default false), render tests for the hidden Tracking tab, stop names and photo links **[review]** (done 2026-12-20: config `LIVE_LOCATION_ENABLED` / `BOARDING_PHOTOS_ENABLED` (off) are the master off, next to `SOS_ENABLED`; per school `tenant_settings.live_location` (new, off) and `photo_on_tap` (default now off) — human decision; `GET /api/me` → `features{sos, live_location, boarding_photos}`, `GET /api/admin/me` the server halves; app and portal read them (off until answered, `features.ts` constants gone); the tracking screen sends a parent home while off; render tests with `@testing-library/react-native` 13.3.3 + `react-test-renderer` 19.1.0 (approved), `make test` now runs the app's jest suite. Builds before M8R.11 keep the views hidden — see M8R.2)
- [x] M8R.11a From the M8R.11 review, before M8R.2 turns positions on: the server enforces the switches too — parent live/tracking and boarding-photo endpoints answer 404 while `features` (config + school setting) is off, so an old build or a direct call can't read them; two-school tests **[review]** (done 2026-12-20: `auth.SchoolFeatures` — one place for `/api/me` and the endpoints, no query while both server halves are off; `GET /parent/live/{route_id}` and `GET /parent/boardings/{id}/photo` answer the foreign-id 404 after 401/403; `TestParentFeatureSwitches` (three schools: on, off, live-only; config off / on / one switch at a time; signed out → 401); the scope walk and the live/photo/ETA tests turn both halves on)
- [-] M8R.11d From the M8R.11a review: while boarding photos are off, `has_photo` on `/parent/children/{id}` and `/parent/trips/{id}` still says true (the photo itself 404s; an old build would show a broken link) — waits for a human decision: force `has_photo` false while off, or document it as ungated
- [-] M8R.11e From the M8R.11a review: the staff live board (`GET /school/live`) and the crew trip live view (`GET /crew/trips/{id}/live`) are not behind `live_location` — waits for a human decision: gate them too, or keep positions visible to staff (docs/02 A34)
- [x] M8R.11b Previa admin: set a school's `live_location` / `photo_on_tap` from the school's admin page (audited), instead of SQL (done 2026-12-20: `PATCH /api/admin/schools/{id}/switches` `{from, live_location, photo_on_tap}`, 409 `switches_changed`, audited `school.switches_changed` before/after, a school without a settings row gets one; `GET /api/admin/schools/{id}` → `switches`; "Parent features" card — support/superadmin save, photo switch hidden while `BOARDING_PHOTOS_ENABLED` is off like the wizard, privacy-notice reminder as text only (human decisions); `TestSchoolSwitchesTwoSchools`)
- [x] M8R.11c Existing schools' `photo_on_tap = true` rows were kept by migration 00032 (only the default changed), so turning `BOARDING_PHOTOS_ENABLED` on later would show photo links for them without a new opt-in (done 2026-12-21, human decision: reset — migration 00033 sets them false with a `school.switches_changed` audit row per school, actor `migration 00033`; the M8R.11b card also shows the photo switch while it is on, even with `BOARDING_PHOTOS_ENABLED` off, so it can be turned off there)
- [x] M8R.20 Rev R bench rig, human decision 2026-12-18 (docs/09 V28): Claude writes the parts list (ESP32-S3-MINI-1-N8 board, R300 + one antenna, SP4T board, A7670C, LIS3DH, door pod parts) and the wiring from docs/12 §0 and the Rev R sheets; Shubham orders **[human]** (done 2026-12-21: `hardware/rev-r-rig/parts.csv` order list with candidates/"select", `README.md` wiring on the R1 GPIOs, RF/power safety, arrival checks — DevKitM-1 UART0 bridge, R300 UART level/EN, SP4T truth table, TAMPER on non-RTC GPIO39; ordering is Shubham's)
- [x] M8R.3 Protocol for Rev R, one `/device-protocol` change, additive v1: event kinds for door events (card EPC + in/out hint), cabin-scan results as changes against the previous scan (scan id, reason — after-stop, campus boarding, departure, empty-bus — and empty flag), empty-bus scan results, stopped/moving; card ids in events and `config.roster` widened to UHF EPC (96- and 128-bit hex; hex 8–20 stays valid); optional Rev R scan settings in config; status with reader/antenna/modem health and no `cam`; `t` from network time (`tq`); no fixes and no photos from Rev R. Schema + examples + docs/13 (incl. a Rev R data budget in §8) + firmware codec with host tests against the examples + ingest validation and storage in `unit_events` (stored only; reconciliation is M8R.4) + the simulator sends each new kind; `protocol-guardian` passes **[opus] [review]**
- [x] M8R.27 Staff in the app (human decision 2026-12-18, A36): owners, admins and transport managers sign in to the existing app (portal password, install-bound session like crew), a staff tab set with the alerts inbox (acknowledge/resolve) and push tokens, so every high/critical alert push reaches them (closes the M4.5 open item); walker and two-school tests **[opus] [review]**
- [x] M8R.28a Review follow-ups (M8R.28): the bell lists high/critical alerts before normal ones, so 20 open normal alerts can't hide one; `AlertRef` (bus/route/student of an inbox alert) nullable in the huma schema, `make gen-api`
- [x] M8R.28 Portal notifications for staff (human decision 2026-12-18, A36): a notification bell with unread alerts of the user's scope on every portal screen and a sound for high/critical ones, polled like the SOS list (update the frontend rule's polling exception in the same change) **[review]**
- [x] M8R.16 Admin start/end from the portal (human decision 2026-12-18, docs/09 V21): a school user with the `transport` permission (as the inspection override) starts or ends a bus's trip on the Trips page under the same rules as a driver start (one running trip per bus, `ended_by`, unit TRIP_* commands, trip pushes); docs/05 §1 updated; two-school tests **[review]**
- [x] M8R.16a Trip start/end shared by the driver app and the portal: one helper for the bus's running-trip check, `trip_running` message and auto-end (now copied in driver/trips and tenant/trips); test an admin end of an earlier day's running trip (review of M8R.16); a campus-scoped user can't end or see another campus's running trip on the bus (409 `trip_running_elsewhere`, human decision 2026-12-21)
- [x] M8R.12 Rev R liveness: a bus is online from any unit message (status, telemetry, ack), not only from fixes; the offline detector and `unit_offline` work for a unit that never sends a fix; reader/antenna/modem health from status on `/admin → Units`; simulator scenario with a fix-less unit that drops and comes back; needs M8R.3 **[review]** (done 2026-12-21: ingest marks a unit online in `bus_units.last_status` on its first message of any kind after a disconnect, sweep or restart, offline on a disconnect and in the minute sweep (`SweepOfflineUnits`); the live board, parent/crew live and dashboard read online from the installed unit, not `vehicle_live`; `unit_offline` already ran on `last_seen_at` — `TestFixlessUnitLiveness` proves it raises and clears for a fix-less unit; `/admin → Units` shows online and health (reader, antennas, modem, signal, camera) from the last status, kept while offline; scenario `rev-r-liveness` with `expect.presence` — dry-run checked, not yet run against `make run`; review: no blockers or majors; noted: `MarkOnline` is one DB write under the unit's lock, only on an offline→online change)
- [x] M8R.5 Cards: UHF EPC ids in `rfid_cards` (`docs/schema.sql` → migration → `make sqlc`; CHECK widened to the M8R.3 formats, hex 8–20 still valid), portal issue screen takes an EPC typed or from a USB desk reader in keyboard mode (no new dependency; reader model: docs/09 V19), rosters carry EPCs; two-school tests; needs M8R.3 **[review]** (done 2026-12-21: migration 00035 — the CHECK is exactly the unit's lengths 8/14/20/24/32 hex (`protocol.CardIDPattern`), not any 8–20, human decision recorded in docs/09 V26; a guard stops it if a stored uid has another length; `NormalizeUID` and the portal take an EPC typed or from a keyboard-mode desk reader; simulator scenarios may use EPC cards; `TestEPCCardsTwoSchools` + an EPC roster check in `TestDownlinkTwoSchools`; review: no blockers or majors)
- [x] M8R.4 Ingest reconciliation, rows 1–6 of the docs/05 §3 Rev R table (door + found → boarded; found by scan → boarded, a minute later; got off + absent → dropped; absent once → wait; absent twice → dropped at the stop after the last sighting, flagged; got off but still found → door event withdrawn): server-side per-trip card state, boardings with `source_key`, parent notices in the same tx (invariant 5), the per-student lock shared with manual marks; a "stop" is the unit's stopped period (no stop name until M8R.2); host tests for the table, two-school integration; Rev R simulator unit + scenarios (35 boarding at one stop, missed door read found by scan, absent twice, withdrawn door event) and `/simulate` updated for Rev R (tap scenarios kept); needs M8R.3, M8R.5 **[opus] [review]**
- [x] M8R.4a Rev R ingest hardening (M8R.4 review): partial index on pending door events (`unit_events` DOOR, result `pending`) so a scan doesn't read the bus's day of events; decide with the human how a scan whose previous set isn't known (its `pv` not on record) treats a found card of a child not on the bus — now boarded by scan, so a card left on the bus after a got-off could board again until a full-list scan
- [x] M8R.13 Empty-bus scans and campus lists (docs/05 §3): any card found by the unit's scans at 2 and 10 min after ignition off → a "child or card left on the bus" alert (new kind, high like the other safety alerts) to the trip's attendant (the driver when there is none) and the transport desk through staff app pushes and portal notifications (docs/09 V25; M8R.27, M8R.28); the last moving scan before a to-school trip ends stored as its "arrived with" list, and a from-school trip's three departure scans — at boarding, once most of its riders are read, and when the bus moves off the campus (human decision 2026-12-18) — as its departure list (portal trip detail); `/push-notifications` updated (SOS channel dormant, the new alert); two-school + simulator scenario; needs M8R.4 **[opus] [review]**
- [x] M8R.13a Left-on-bus hardening (review of M8R.13): a per-bus advisory lock so two concurrent empty-bus scans with no open alert can't both raise; key the alert on the ignition-off rather than a 1 h window (a second ignition-off within the hour while the first is open is folded into it); campus scans attached to a trip get their `trip_id` set so the follow-up stops re-reading them; test a resolved alert then a later empty-bus scan **[review]**
- [x] M8R.14 Not on the bus (human decisions 2026-12-18 & 2026-12-25, docs/09 V22): judged when a to-school trip ends at the campus, and after a from-school trip's three departure scans (M8R.13); a student of that route not marked absent and not found on **any** of the school's buses is recorded as not boarded (absent for the trip) and the transport admins are notified (staff push + portal); a later read on another bus clears it; docs/05 §3 updated; two-school tests + simulator scenario; needs M8R.4, M8R.13, M8R.27 **[opus] [review]** (done 2026-12-26: migration `00039_not_on_bus.sql` widens `alerts.kind` with `not_on_bus`, adds forced-RLS `trip_not_boarded` with column-scoped `sf_app` `SELECT, UPDATE(cleared_*)`, `trips.not_on_bus_judged_at`, and partial index `unit_events_no_trip_reads`; one `high` `not_on_bus` alert per trip with count-only staff pushes and resolved `InboxAlert.students`, zero parent/crew pushes, auto-resolving on later unit/manual-mark reads under advisory lock space `4`; portal bell/`/alerts`/`/trips` + mobile `en`/`gu`/`hi` staff alerts updated; `make schema-diff`, `make test-integration` (`TestRevRNotOnBusTwoSchools`), live `make sim SCENARIO=rev-r-not-on-bus`, and all Carbon `/break`/`/hack`/`/verify`/`/customer` gates passed)
- [x] M8R.26 Automatic trip start (human decision 2026-12-18, docs/09 V37): a scheduled trip that neither the driver nor an admin has started is started by the server once its planned start time has come and the bus's unit is reading cards; recorded as an automatic start; unit TRIP_START command and trip pushes as for an app start; the earlier `no_trip` reads are decided on the trip (M4.2a rule); the automatic end is M8R.29; docs/05 §1 updated; two-school tests + simulator scenario; needs M8R.4; once trips start by themselves, check the left_on_bus alert reaches the crew (M8R.13 pushes only the desk when the bus had no trip — kept until here, human decision 2026-12-23) **[opus] [review]** (done 2026-12-26: `prepareAutoStartsForBatch` pre-pass in `StoreEvents` + 10 s `TripFollowUp.autoStart` auto-start scheduled trips (`started_by = 'auto'`, `unit_id` refreshed, ungated on `inspection_failed`) on Rev R `DOOR`/non-`empty` `SCAN` active-school card reads in `[planned_start - 30m, planned_start + 2h]` under `trips row → locks.BusTrips`, auto-ending older running trips (`ended_by = 'auto'`), queueing `TRIP_START` + `trip_started` pushes, and re-deciding pre-start `no_trip` `TAP`/`DOOR`/moving `SCAN` reads oldest-first (`camp`/`dep` stay list-only) so `left_on_bus` links to the trip and pushes crew; `ExistingUnitEventSourceKeys` + `LockScheduledTripForAutoStart` TOCTOU guards; `TestRevRAutoStartTwoSchools`, live `rev-r-auto-start` simulator, and all Carbon `/decide`/`/break`/`/hack`/`/verify` gates passed)
- [x] M8R.30 Driver's phone position during a running trip (human decision 2026-12-18, A38): the crew app sends the phone's GPS position to a new crew endpoint while the trip runs (location permission for crew only, only during a running trip — mobile rule), kept only for the trip's end check (not the live map; manual marks still send none, M8R.10) and expiring with positions (docs/07 §3; privacy notice updated); reported in the background too, screen locked, with "always allow" and precise location (human decision 2026-12-18, docs/09 V39): `expo-task-manager` through `/add-dependency`, the location task stops when the trip ends, `.agents/rules/mobile.md` and the store declarations (docs/15, `mobile/store/listing.md`) updated; walker + two-school tests **[opus] [review]** (done 2026-12-26: migration `00040_trip_crew_positions.sql` adds forced-RLS `trip_crew_positions` with append-only `sf_app` `SELECT, INSERT` isolated from `positions`/`vehicle_live` (`A38`) and purged via `PurgeTripCrewPositions` on `position_retention_days`; `POST /api/crew/trips/{id}/positions` accepts 1..20 fixes for the running trip's driver/attendant (`404` foreign/unassigned, `409 trip_not_started`, `12/min` per-crew rate limit); `expo-task-manager` `~14.0.9` approved via `/add-dependency` drives `sumarg-crew-trip-location` (`30 s` / `20 m`) with `en`/`gu`/`hi` crew-only Prominent Disclosure, rolling 4G retry buffer, serialized start/stop lifecycle, and immediate teardown on trip end/`401`/`403`/`404`/`409`/`423`/sign-out; `docs/02`, `docs/04`, `docs/07`, `docs/15`, `privacy.html`, `listing.md`, and `.agents/rules/mobile.md` updated; `TestCrewTripPositionsTwoSchools`, `TestCrewAppWalker`, `TestRetentionTwoSchools`, mobile Jest `103/103`, and all Carbon `/decide`/`/break`/`/hack`/`/verify`/`/customer` gates passed)
- [x] M8R.29 Automatic trip end (human decision 2026-12-18, docs/09 V37): a running trip ends by itself when the unit's cabin scan finds no cards on the bus **and** the driver's phone (M8R.30) is inside the campus geofence; ended at the time both hold, recorded as an automatic end, unit TRIP_END and trip pushes as for an app end; the 00:30 end of trips left running stays as today; docs/05 §1 updated; two-school tests + simulator scenario; needs M8R.13, M8R.26, M8R.30 **[opus] [review]** (done 2026-12-26: post-commit `tryAutoEndBus` in `StoreEvents` + keyset-paginated `TripFollowUp.autoEnd` woken by geofence-gated `NOTIFY sf_trips` on `POST /api/crew/trips/{id}/positions` auto-end running trips (`ended_by = 'auto'`, `ended_at = GREATEST(started_at, scan_at, fix_onset)` clamped `<= now`) under `locks.BusTrips → FOR UPDATE OF t SKIP LOCKED` when an unbroken known 0-card `stop`/`empty` `SCAN` (after settling `PendingDoors`, deferring for pre-start `no_trip` `recheck`, excluding pre-start `IGN_OFF` `empty` scans, and linking `trip_id` on ending `empty` scans) pairs with an unbroken per-crew in-campus `trip_crew_positions` visit from an active assigned driver/attendant (`<= geofence_m`, `scan <= fix_latest + 10m`, cross-crew contradiction, yard-start `geofence_m + 100m`, and manual/`from_school` onboard rider guards), atomically queuing `arrived_school` pushes and unit `TRIP_END`; `docs/05 §1` & `docs/09 V37` updated; `TestRevRAutoEndTwoSchools` (7 sections), 41 `TestEvaluateAutoEnd` cases, live `rev-r-auto-end` simulator, and all Carbon `/decide`/`/break`/`/hack`/`/verify` gates passed)
- [x] M8R.6 Firmware Rev R logic in `src/logic/` (pure C++17, host tests, no board): per-card state table OUT / AT_DOOR / IN (2 reads in 3 s or one strong read, 60 s hold-off, thresholds from config), door watch while stopped, cabin scan 20 s after moving off (4 antennas, 12 s, switch only between rounds), from-school departure scans at the campus (at boarding, once more than half of the trip's riders in the config are read (confirmed 2026-12-18), and when moving off — docs/05 §3), stopped/moving from accelerometer + ignition, empty-bus scans at 2 and 10 min after ignition off, change-only output through the M8R.3 codec; fits ESP32-S3-MINI-1-N8 without PSRAM (A35); pins wait for M8R.21; needs M8R.3 **[review]** (done 2026-12-27: pure C++17 `RevRLogic` in `firmware/src/logic/{rev_r.h,rev_r.cpp}` + `codec.{h,cpp}`/`codec_impl.h` & `build_config.h` (`sizeof(CardEntry) == 32`, `sizeof(RevRLogic) <= 16384`, `JOURNAL_RECORD_MAX = 4608`, `REV_R_CONFIG_ARENA_BYTES = 48 KB` with `skip_route_geo`, zero heap/Arduino/IDF headers); Door-only `DoorWatch`, SP4T round-gated 4-antenna cabin scans with 2-miss hysteresis, delta + full-list overflow fallback, `newly_in` `hold_s`, 3 `from_school` campus departure scans with gate-stop & cranking retries, post-`IGN_OFF` empty-bus scans preserved across `set_trip` + `M8R.26` pre-start card preservation, `CardFilter` + 3-tier FASTag eviction, parked button drain guard, and 64-bit integer/Arena overflow checks; `make fw-test` `37/37` passed (`15` `rev_r`, `18` `codec`, `4` `boarding`) and Carbon `/break` + `/verify` (`sec-auditor` `SHIP` + `qa-verifier` `PASS`) passed)
- [x] M8R.32 Multi-institution metadata & `en`/`gu`/`hi` adaptive Campus/School vocabulary (human decision 2026-12-27, docs/02 A40, docs/09 V40): migration `00041_institution_kind.sql` (`tenants.institution_kind IN ('school','university','trust')` default `'school'`, widen `tenants.board` with `'UGC'`, `'AICTE'`, `'state_university'`, `'autonomous'`), expose `institution_kind` in `GET /api/me` and `/api/admin/schools` wizard/detail, generalize pre-login/store/DLT copy (`Sumarg: Campus & Bus Safety`, `"Campus / Institution Code"`) and wire the 6-token post-login `en`/`gu`/`hi` dictionary across `frontend/`, `mobile/`, `android/`, and `ios/` while keeping `/api/school/*` paths and SQL enums frozen; two-school tests + `make gen-api` **[review]** (done 2026-12-27: migration `00041_institution_kind.sql` + `docs/schema.sql` (`make schema-diff` clean), `Principal.TenantInstitutionKind` + `MeBody.school.institution_kind`, `/api/admin/schools` create/list/detail + `platform_audit_log`, `frontend/src/lib/vocab.ts` + `/admin/schools` wizard & detail, `mobile/` `en`/`gu`/`hi` (`111/111` Jest), `android/` (`325` keys, `:app:testStagingDebugUnitTest` green), `ios/` (`324` keys, `swift build` green), `TestSchoolInstitutionKindAndBoard` two-tenant test, and Carbon `sec-auditor` `SHIP`)
- [x] M8R.33 Student login (4th mobile role `student`, `/api/student/*`, human decision 2026-12-27, docs/02 A40): migration `00042_student_login.sql` (`tenant_settings.student_login_enabled` + `student_self_absence` default `false`, `students.mobile` `^[6-9][0-9]{9}$` + `app_access` + `language` + partial unique index `students_active_login_mobile`, `sessions.student_id` + `'student_app'`, `otp_challenges.scope IN ('parent','student')` with shared per-mobile SMS rate cap, `notifications.student_id` with `s<student_id>` dedupe prefix, `absences.by_student`, `announcement_reads.student_id`, `audit_log.student_id`; zero `sf_app` `DELETE` grants); even-timing anti-oracle `POST /api/student/auth/otp/{send,verify}`, strict self-only `404` `/api/student/{me,home,trips/{id},live/{route_id},absences,announcements,notifications}`, instant `sessions_student` revocation when `app_access` or `status` turns off, atomic guardian co-notification on student self-absence, and portal Settings + Student `mobile`/`app_access` controls; `TestStudentAuthAndScopeTwoSchools` + `TestStudentAppWalker` + Carbon `/hack` & `/verify` **[opus] [review]** (done 2026-12-27: migration `00042_student_login.sql` + `docs/schema.sql` (`make schema-diff` clean), domain-separated HMAC student OTP (`otp_challenges.scope='student'`, shared hourly SMS rate cap), fail-closed `student_app` sessions with instant revocation on `student_login_enabled`/`app_access`/`transport`/`status`/mobile rotation and redacted `audit_log` mobiles, self-only `404` `/api/student/*` incl. Digital Bus Pass `card_last4` & `live_location` stop-name gating, atomic guardian co-notifications in `en`/`gu`/`hi` on self-absence create & cancel, portal `/settings` + `/students` controls, `TestStudentAuthAndScopeTwoSchools` + `TestStudentAppWalker`, and Carbon `sec-auditor` `SHIP` + `/hack` findings remediated)
- [x] M8R.34 Interactive dashboard aggregate APIs (human decision 2026-12-27, docs/02 A41): enrich `GET /api/school/dashboard` (`db.InTenantReadOnly`, `≤ 4` SQL statements, `p95 < 50 ms`, campus `404` scope: fleet/Rev R unit health & 30-day compliance rollup, today's trips + per-trip boarding/sweep breakdown, 30-min IST boarding activity buckets, top open alerts + pending counts) and `GET /api/{parent,student}/home` (`≤ 3` SQL statements: hero leg state, stop schedule strip, `live_location`-gated state, unread notices); two-school + 30-bus surge `/break` tests + `make gen-api` **[opus] [review]** (done 2026-12-27: `Dashboard`/`DashboardActiveTrips`/`DashboardActivityBuckets`/`DashboardOpenAlerts` in `queries/tenant/dashboard.sql` & `internal/tenant/dashboard` (`≤ 4` SQL statements inside `db.InTenantReadOnly`, `?campus_id=` `404` scope, DPDP count-only `not_on_bus` alert messages, `students.transport` partial-index filter, trip-aligned `empty_scans_clear`) + enriched `GET /api/{parent,student}/home` (`≤ 3` SQL statements: `bus_label`, `bus_reg_no`, active `driver_name`, `stage`, `unread_notifications`) + `make sqlc` & `make gen-api`; `TestDashboardTwoSchoolsAndCampusScope`, `TestDashboard30BusPeakSurge` (`p50=37ms, p95=41ms`), `TestHomeEnrichedParentAndStudent`, and Carbon `/break` + `/verify` (`sec-auditor` `SHIP`) passed)
- [x] M8R.35 Web Portal interactive command-center & Master-Detail split workspaces (`frontend/`, human decision 2026-12-27, docs/02 A41): pure-SVG Trip Progress & Rider Accountability rings + IST boarding activity bars (zero new npm packages), clickable KPI filter tiles, Adaptive Live Operations Canvas (seamless Fleet Map dock when `features.live_location` is on, zero broken-map banner when off), `DR-07` Empty-Bus Sweep & 4-antenna unit health card, inline 1-click alert triage, and persistent `62% / 38%` Master-Detail split workspaces with sticky tabbed right-hand Inspector drawers across `/live`, `/trips`, `/fleet`, `/routes`, and `/students` (`30 s` foreground query refresh); `deslop_scan.py` + IDE `/browser` + `/customer` **[deslop] [review]** (done 2026-12-27: pure-SVG `DonutRing` & `ActivityBars` in `frontend/src/shell/charts.tsx`, URL-synced `useInspector` & `SplitWorkspace` (`?inspect=<id>&tab=<key>`, `<1100px` slide-over) in `frontend/src/shell/inspector.tsx`, `useDashboard(campusId)` `30 s` foreground refresh, interactive `/dashboard` command center + `DR-07` sweep/antenna/30-day compliance strip + 1-click alert triage + lazy `DockedFleetMap`, and `62%/38%` Master-Detail inspectors across `/live`, `/trips`, `/fleet`, `/routes`, and `/students` with Rev R fix-less `/live` parity; `tsc -b`, `vite build`, `deslop_scan.py`, Carbon `sec-auditor` `SHIP`, and `customer-india` `READY FOR SCHOOL PILOT` passed)
- [x] M8R.36 4-role Mobile interactive dashboards + `Student` role & Live Digital Bus Pass (`mobile/`, `android/`, `ios/`, human decision 2026-12-27, docs/02 A40–A41): 4-role auth & switcher (`Parent`, `Student`, `Crew`, `Office`), `Student` 3-tab console (`Home · Bus Pass · Notices`) featuring the anti-screenshot live-ticking IST Digital Campus Bus Pass, Hero Live Ride Card + 3-stat `tabular-nums` strip + Vertical Today Journey Stepper across `Parent` & `Student`, policy-gated self-absence, and `en`/`gu`/`hi` parity with zero new packages; `deslop_scan.py` + unit/preview checks **[deslop] [review]** (done 2026-12-27: 2x2 4-role auth switcher + HTTP `200` student OTP send/verify + `SecureStore`/Keystore/Keychain `"student"` session persistence across `mobile/`, `android/`, and `ios/`; 3-tab `Student` console (`Home · Bus Pass · Notices`) with `server_time`-anchored 1 s live-ticking IST Digital Campus Bus Pass (`FLAG_SECURE` on Android, route codes on pass face), Hero Live Ride Card + 3-stat `tabular-nums` strip + Vertical Today Journey Stepper (`stop.name` gated behind `features.live_location`), 7-day policy-gated self-absence (`by_student` cancel guard + guardian co-notification copy), and full `en`/`gu`/`hi` parity (`122/122` Expo Jest, `:app:testStagingDebugUnitTest` `367` keys green, Swift 6 `swift build` `357` keys green, `deslop_scan.py` clean, Carbon `sec-auditor` `SHIP` + `customer-india` `READY FOR SCHOOL PILOT`; `android/` and `ios/` strangler trees held in working tree pending human `/add-dependency` Maven sign-off)
- [x] M8R.37 Multi-institution staging demo seed & DPDP/docs sweep (`M11.2`, `docs/01,04,05,07,15`): add university + student-login demo personas alongside K-12 in `migrate seed --staging-demo`, update `docs/05`, `docs/07 §3`, `frontend/public/privacy.html`, `mobile/store/listing.md`, and `infra/staging/demo-note.md` **[review]** (done 2026-12-27: `DemoUniversityCode = "demo-uni"` & `seedUniversityDemo` in `backend/cmd/migrate/demo.go` alongside K-12 `demo` under `APP_ENV=staging` + `sf_owner` + `stagingGuard` + `is_demo` guards, seeding UGC `institution_kind='university'`, `student_login_enabled` + `student_self_absence`, 2 campuses, 2 shuttles, 4 routes, 32 role-labelled `app_access` students on `9200000001..32` with 24-hex UHF EPC cards & standing `by_student` absence; updated `docs/05`, `docs/07 §3`, `frontend/public/privacy.html` removing leftover Rev B student boarding-photo claim, `mobile/store/listing.md`, and `infra/staging/demo-note.md`; `TestSeedDemo`, `TestSeedUniversityDemo`, `TestStagingGuardRefusesLiveSchool`, and Carbon `sec-auditor` `SHIP` passed)
- [x] M8R.17 Rev R hardware record and review tooling: `hardware/rev-r/SPEC.md` + `bom.csv` matching the Rev R sheets given to the PCB supplier (docs/12 §0: blocks, power, connectors, 4 antennas, door pod, pin table marked unverified, build B parts as candidates); refresh `/hw-design-review`, `/hw-bringup` and the `hardware-bringup` agent for Rev R (no camera, GNSS, SOS or SD; R300, SP4T, A7670C, LIS3DH, ignition, door pod) and for reviewing the files the supplier hands over (docs/09 V35); acceptance: `/hw-design-review` checks Rev R parts only **[review]** — shipped 2026-12-28: `hardware/rev-r/SPEC.md` + 37-row Build B `bom.csv` (₹5,160/unit excl. GST; 23 R1 candidate GPIOs marked UNVERIFIED), refreshed `hardware/README.md`, `hardware/checklists/*`, `hardware/scripts/netlist_summary.py` (`GPIO26–32` flash + `ACC_INT` wake; 7/7 tests), `/hw-design-review`, `/hw-bringup`, and `sr-firmware-hw` for Rev R + KiCad/non-KiCad `V35` supplier handoff (`/verify` PASS by `sec-auditor` + `qa-verifier`)
- [x] M8R.18 Onboarding for Rev R (`onboarding/` only): `cards.csv` + `validate.py` (+ tests) accept EPC ids as M8R.5; `school-checklist.md` and `03-installation.md` drop the tap, SOS, GNSS and photo checks for the Rev R ones (antennas fitted, a door read and a cabin scan seen on `/admin → Units`, CSQ); the bus survey records the tracker vendor and the tracker's device id per bus (for M8R.2); needs M8R.5 **[review]** — shipped 2026-12-29: `onboarding/validate.py` (`8|14|20|24|32`-hex UHF EPC/legacy normalization + `vltd_vendor` required when `vltd_device_id` set) + `onboarding/test_validate.py` (10/10 OK), `templates/vehicles.csv` + `demo/{vehicles,cards}.csv` (24-hex EPC-96 + `vltd_device_id`, `0 problem(s)`), and Rev R onboarding/install/quick-card docs refreshed (`/verify` PASS by `sec-auditor` + `qa-verifier`)
- [x] M8R.19 Docs sweep for Rev R, wording only, no new rules: docs/01 product line and S6/S8/S9, docs/03 sizes without photos, docs/06 `make sim` line, docs/07 threat table (card swapping without photos), docs/10 unit cost from A33 (price V2 untouched), docs/15 store labels and SIM form factor; docs/01 Phase 1 acceptance = the seven pilot checks in docs/12 §0 + the V20 threshold (docs/09 V30, human decision 2026-12-18) — shipped 2026-12-29: wording-only Rev R sweep across `docs/{01,03,06,07,10,15}*.md` (`₹5,160` Build B unit cost, `V2` `₹1,000` price untouched, `V30` + `V20` Phase 1 acceptance, nano-SIM + `≈ 30 MB/mo`, no boarding photos)
- [-] M8R.31 Unified two-tier optical brand mark and multi-surface icon pack (human decisions 2026-12-27, docs/02 A39): Tier 1 `1024×1024` Master Tactile App & Web Hero Icon (`ios/App/Assets.xcassets/AppIcon.appiconset`, `android/` adaptive layers, `mobile/assets/`, `apple-touch-icon.png`) + Tier 2 `< 2 KB` 1-color `docs/brand/logomark.svg` (`favicon.svg`, `ic_launcher_monochrome.xml`, FCM `ic_stat_notify.xml`, UHF PVC card stamp) and `Sumarg: Campus & Bus Safety` listing scrub; zero new dependencies **[deslop] [review]** — waits for Founder + COO visual benchmark lock / human app-icon specialist sign-off
- [-] M8R.15 Daily list of cards never read on any scan, for the attendant (docs/05 §3) **[review]** — waits for docs/09 V31 (when and where it is shown)
- [-] M8R.2 Vendor GPS in the worker (when the API arrives): bus ↔ tracker id on `vehicles`, positions into `positions`/`vehicle_live` (live map, ETA, stop names come back with it), outbound HTTP only in the worker, secrets via config; a fake vendor in the simulator; turning live location on is server-driven since M8R.11 (config `LIVE_LOCATION_ENABLED` + the school's `tenant_settings.live_location`, no app release) — **but only for app builds that contain M8R.11**: older builds (e.g. staging APK c1f1a26e) keep the views hidden for good (safe, just dark), so a store build with M8R.11 must be on parents' phones before the vendor feed goes live; per school from its /admin page (M8R.11b) **[opus] [review]** — waits for M8R.1 (API docs and credentials). Decided (docs/09 V29): the worker polls on a schedule, every few minutes and when a unit reports a stop, within the vendor's rate limits; open question from M8R.12 (2026-12-21): "online" on the live board, the apps and the dashboard is the boarding unit's connection, so with vendor positions a moving bus can show offline — decide before the feed goes live what staff and parents see (e.g. "unit offline" plus position freshness); then split into one-session tasks (positions without a unit — `positions` needs `unit_id` and `seq` today; vendor adapter; feeding stop detection and fix alerts; turning the switches on)
- [-] M8R.7 Board: Rev R schematic/layout review from exports (`/hw-design-review`), 2–3 supplier quotes for 32 units (R300, A7670C, SP4T) **[human] [review]** — waits for the PCB supplier's design, files and quote from the Rev R sheets (docs/09 V27, V35: files expected within about a week of 2026-12-18)
- [-] M8R.21 Rev R bring-up (rig or first boards, `/hw-bringup`): measured pins into `board_pins.h` as a new HW_REV + PlatformIO env, 8 MB partition table with A/B OTA and the journal, CI builds it **[hw]** — waits for the M8R.20 rig to arrive, or boards from M8R.7
- [-] M8R.22 Rev R drivers, each with `selfTest()`: R300 UART (frame parser in `src/logic/` with host tests), SP4T switching between rounds, LIS3DH + ignition, door pod LED and button, buzzer, tamper, VBUS sense; wired to the M8R.6 logic **[hw] [review]** — waits for M8R.21
- [-] M8R.23 Journal in flash (7 days, seq, acked pointer; logic host-tested) + A7670C modem/MQTT/TLS (TinyGSM if it supports the A7670C, else `/add-dependency`), network time, backlog replay oldest-first, config/cmd, acks, backoff when a PUBACK doesn't come (from M7.2/M7.4) **[hw] [review]** — waits for M8R.21
- [-] M8R.24 OTA A/B + signature verify + rollback, Rev R provisioning image and steps (new section at the end of docs/12), `/release-firmware` and `/provision-unit` updated for Rev R (from M7.5) **[opus] [review] [hw]** — waits for M8R.23
- [-] M8R.25 Soak test: 8 h on the bench against the simulator's server with power cuts, no-signal periods and ignition cycles with empty-bus scans (from M7.6) **[hw]** — waits for M8R.24
- [-] M8R.8 Pilot on 2 KSV buses (12 V + 24 V), 2 weeks, real cards: the seven checks in docs/12 §0 **[hw]** — waits for boards (M8R.7), firmware (M8R.25), server (M8R.4, M8R.12–M8R.14) and production (M9.1)
- [-] M8R.9 Batch of 32 (30 buses + 2 spares): assembly, provisioning (Rev R steps from M8R.24), install, `/admin → Units` **[human] [hw]** — waits for a passed pilot (M8R.8, docs/09 V20)

### M8 — Hardware: SB-C1 carrier for the first schools *(superseded by M8R, 2026-12-18 — kept for history)* (≈ 5–7 weeks elapsed, mostly human + lead times)
Process and gates: `hardware/README.md`; requirements: `hardware/sb-c1/SPEC.md`; decisions: docs/12.
- [-] M8.1 Designer engaged (docs/09 H9), KiCad 10.0.x installed, SPEC.md walked through and signed off; enclosure shortlist **[human]** — superseded by M8R (2026-12-18)
- [-] M8.2 Carrier + panel schematic using the M7.1 free-pin table; ERC clean; `/hw-design-review c1 schematic` → fixes **[review]** — superseded by M8R (2026-12-18)
- [-] M8.3 Layout (2-layer), DRC with schematic parity, 3D fit with the Waveshare model and enclosure; `/hw-design-review c1 layout` **[review]** — superseded by M8R (2026-12-18)
- [-] M8.4 Fab release (`checklists/fab-release.md`), two quotes, order 10 boards + parts + enclosure/harness samples **[human]** — superseded by M8R (2026-12-18)
- [-] M8.5 Bring-up on every board (`sb-c1/bringup-test.md` §1–§2); fill `board_pins.h` HW_REV 1; `pio run -e sb_c1` in CI green **[hw]** — superseded by M8R (2026-12-18)
- [-] M8.6 Heat gate, parked drain, ESD (`bringup-test.md` §3–§4); decide revB scope (battery/charger move?) **[hw]** — superseded by M8R (2026-12-18)
- [-] M8.7 Bus trial: one 12 V and one 24 V bus, two weeks, daily log **[hw]** — superseded by M8R (2026-12-18)
- [-] M8.8 Batch build for the first schools: assembler, goods-in checks, test jig, provisioning station (docs/12 §9) **[human] [hw]** — superseded by M8R (2026-12-18)

### M9 — Launch and the onboarding pipeline (3 d build + per school; resumes after M12)
Registrations run from day 1 in parallel (docs/15 §1: start R1 D-U-N-S, R7 DLT entity, R10 M2MSP, R14 Mistral API key now).
- [-] M9.1 Production on Previa's in-house edge server (human decision 2026-12-18, A37): CI-built amd64 images pushed to a private registry (GHCR) on a tag, deploy = `docker compose pull && up -d` with migrations first and rollback to the previous tag, the M11.1 compose, public HTTPS and MQTT :8883, TLS certificates, firewall, Nginx, encrypted off-site backups, monitoring, power/internet failure runbook; docs/06 §1 rewritten for the edge server, `.agents/rules/infra.md` and the AGENTS.md hosting line updated (docs/15 §7) on a Lenovo ThinkEdge SE100 (x86-64, docs/09 V34) with a static IP, 443 and 8883 forwarded, UPS, a second internet line and off-site backups set up by Previa (V32, V33) — waits for the server purchase
- [-] M9.2 Importer for all templates — consolidated into **M12.4** (`docs/16 §9`, covering core + Release 1.0 maintenance/parts/fees/vehicle-stack templates)
- [ ] M9.3 `migrate seed --demo` from `onboarding/demo/` through the importer; `tenants.is_demo` suppresses SMS/push to real numbers and billing; store-review login (docs/07 S17) **[opus] [review]**
- [-] M9.4 `/admin` Support View, Billing, and installer unit-install flow — consolidated into **M12.5** (`docs/16 §10`; `/admin` onboarding board shipped in M1.4b; crew-app route survey optional later)
- [ ] M9.5 Store submissions (organization accounts, docs/15 §2) with the demo school; privacy labels and Data safety from docs/07 §3 **[human]**
- [ ] M9.6 Security floor walk-through (docs/07 §1); DPA and agreement templates reviewed by the lawyer (docs/09 L1) **[opus] [review]**
- [ ] M9.7 First school through `onboarding/school-checklist.md` with extra hypercare; record real durations and update the capacity numbers in `onboarding/README.md`
- [ ] M9.8 Next schools: staggered go-lives (≥ 1 week apart), renewal reminders (agent commission: M6.6, not in Phase 1; docs/10 §5 kept for later)
- [ ] M9.9 App dependency audit, with the next Expo SDK or React Native Firebase upgrade (`npx expo install --fix`) and
  before M9.5: on 2026-12-19 `npm audit` in `mobile/` reported 49 (34 in the app: 12 high, 1 critical). Most come in
  through `@react-native-firebase/app`'s web Firebase SDK (Firestore, gRPC: unused by the native app) and
  `expo-router`'s `query-string`/`decode-uri-component`; the rest are build tools (`cross-spawn`, `tar`, `postcss`,
  `image-size`). Never `npm audit fix --force` (it downgrades Firebase and Expo). Upgrade, re-run, note what remains and
  why it is accepted in docs/07; keep the install scripts of `@firebase/util`, `protobufjs`, `fsevents` unapproved

### M10 — SB-R1 integrated board *(superseded by M8R, 2026-12-18)*
- [-] M10.1 SB-R1 SPEC.md from `hardware/sb-r1/SPEC.md` + SB-C1 field issues; modem/GNSS choice (docs/09 H3) — superseded by M8R (2026-12-18)
- [-] M10.2 Schematic + 4-layer RF layout with an experienced RF reviewer; `/hw-design-review r1` at both gates **[review]** — superseded by M8R (2026-12-18)
- [-] M10.3 Pre-compliance RF/EMC scan; 10 boards; bring-up; HW_REV 2 pins; bus trial **[hw]** — superseded by M8R (2026-12-18)
- [-] M10.4 Compliance filings for R1 per the consultant (hardware/compliance.md); switch new installs to SB-R1 — superseded by M8R (2026-12-18)

### M11 — Staging for demos (human decision 2026-12-18, docs/02 A37) *(done 2026-12-21; current milestone now M8R)*
Staging runs the same compose as production. **For now it runs on Shubham's MacBook** (Docker + a Cloudflare Tunnel;
human decision 2026-12-18, docs/09 V36), so it is up only while the Mac is on, awake and online. A Hostinger KVM 1 VPS
in India is the later option. It holds demo data only: no real children's data, no SMS, no pushes to real numbers.
- [x] M11.1 Staging on the MacBook: `infra/staging/` compose override (images built locally for Apple silicon, memory caps for a laptop, `APP_ENV=staging` refusing SMS and real pushes), `make staging-up` / `staging-down`, migrations before `up`; a Cloudflare named tunnel publishes the portal and API at `staging-sumarg.previasoftwares.com` (no open ports; the tunnel token stays on the Mac, never in the repo; no MQTT exposed — the simulator runs on the same Mac); runbook in docs/06 (new section at the end): start, stop, keep awake while demoing, and the later move to a Hostinger VPS with the same compose; acceptance: the portal and API answer at the staging host from the Mac. Shubham installs Docker Desktop and `cloudflared` and creates the tunnel (infra edits need his OK); the CI image pipeline moves to M9.1 **[review]**
  - 2026-12-18: Shubham logged `cloudflared` in and created the named tunnel `sumarg-staging` (id
    `a8b40709-3e64-4ebf-aa1f-8e0bde2a3307`); its credentials stay in `~/.cloudflared/` on the Mac, never in the repo.
    Still to do in M11.1: the DNS route for `staging-sumarg.previasoftwares.com`, the ingress config, and an upgrade of
    `cloudflared` (2026.9.1 installed, 2026.12.2 current)
  - 2026-12-18: built `infra/staging/` (compose override, web image, Nginx, `staging.sh`, env and tunnel examples),
    `make staging-up` / `staging-down` / `staging-logs`, the `APP_ENV=staging` config rules (stub SMS, no FCM; maps
    and MQTT/TLS optional), `staging.sh init` and the docs/06 §10 runbook; reviewed. Host renamed from
    `staging.sumarg.…` to `staging-sumarg.previasoftwares.com`: Cloudflare's free certificate covers only one level
    under the zone. Accepted: portal and `/api/healthz` answer 200 over HTTPS through the tunnel; login origin check
    passes for the staging host and refuses others (Colima engine, not Docker Desktop). Still Shubham's: run the
    tunnel as a login service (`cloudflared service install`, no sudo), delete the old `staging.sumarg` CNAME,
    optionally upgrade `cloudflared`
- [x] M11.2 Demo data for visuals (staging only; the seed refuses any database not marked staging): one demo school with campuses, 4 buses, routes with stops, ~60 students with guardians, crew and staff logins, a week of trips with boardings, alerts, incidents, absences, requests and announcements, plus a simulator run against staging for fresh trips; logins listed in the staging runbook; replaced later by M9.3's importer-based demo **[review]**
  - 2026-12-19: `migrate mark-staging` (run by `staging.sh up`) and `migrate seed --staging-demo` (`make
    staging-seed`): school `demo`, 2 campuses, 4 buses, 8 routes, 64 students, 5 school days of history, no photos,
    `unknown_card` alerts or SOS (Rev R). `sim --attach demo --route R-0x` (`make staging-sim`) drives a fresh trip.
    Shared demo password and PIN in the staging env file. Postgres on 127.0.0.1:5433. Fixed `make` overriding
    staging's compose ports. Guards also refuse trial and past-due schools. Reviewed. Accepted on staging: the seed
    loaded and a re-run is a no-op; the R-02 trip passed. Known gap until M8R: boardings read as card taps
- [x] M11.3 Apps for viewers: an EAS `staging` profile (API = staging; Firebase optional, so push may be off), an internal-distribution Android APK link; iOS through TestFlight once the Apple account exists (docs/15), screen recordings until then; the portal link and demo logins in one shareable note; the same feature switches as production, simulated data allowed (docs/09 V38) **[human]** (Expo and Apple accounts) **[review]**
  - 2026-12-19: `staging` EAS profile (internal APK, staging API, EAS *preview* environment); `APP_VARIANT=staging`
    in `app.config.ts` builds "Sumarg Staging" as `com.previasoftwares.sumarg.staging` without Firebase (push off);
    feature switches are production's; config tests; shareable `infra/staging/demo-note.md` (no password or PIN);
    docs/06 §5 and §10, docs/15 §3, store runbook. Still Shubham's: `eas init` (commit the projectId), the first
    `eas build --profile staging --platform android`, the APK link in the note, a sideload check on one phone;
    iOS via TestFlight once R2 exists, screen recordings until then
    Check on the first builds: the APK calls the staging host (profile `env` vs. a future preview-environment
    variable of the same name); an iOS staging build starts without `GoogleService-Info.plist`. Known gap until
    M9.3: viewers can't sign in as a parent without Shubham reading the OTP from the logs
  - 2026-12-19: EAS project under the organization `previasoftwares-in` (`previasoftwares` was taken); first
    staging APK built on EAS (build `9e5efde0`), link in the demo note. Fixed the JS bundle: expo-router's
    `react-native-screens` / `react-native-safe-area-context` pinned to SDK 54's versions. Still Shubham's: install
    on one Android phone and sign in against staging
  - 2026-12-19: fixed the app start (built apps opened on "Unmatched Route": the root layout now always renders the
    navigator, `app/index.tsx` for `/`); second APK (build `fbe5d3ee`) in the demo note. Accepted on a real Android
    phone against staging: crew PIN sign-in, driver Home and My Trip with the demo trip, an incident with a photo sent
    (the Android half of the first-build "multipart incident upload" check). iOS: TestFlight once R2 exists
- [x] M11.4 App fixes seen on the first staging APK (2026-12-19, Android): tab bar icons (none set, Android draws
  placeholder boxes); Android clips bold text (incident type chips "Breakdow", stop times "07:0"); empty white card at
  the top of driver Home and the end of My Trip; status bar clock and signal icons invisible on white headers; the
  camera "permission is off" card shows before the system prompt. Check the parent screens on the same build
  — code fixes in 4c3ffe1 (2026-12-19); waiting for a check on the next staging APK (driver screens, camera
  prompt, status bar, clipped text, parent screens); tick after that. Seen on that APK (2026-12-19): sign-in spun
  forever (the staging tunnel stalled about half of the requests; the app now gives up after 20 s and shows "Could
  not reach Sumarg"), and the status bar icons were still white (Expo's Android default; now set in app.json, app
  light-only in both phone modes). Crew had no sign-out (driver More was a stub): added, shared with parents and the
  PIN screen, never waits more than 5 s for the server. Parents could not sign in on staging at all: the worker
  skipped every demo-school SMS before the stub that logs the code; now only a real gateway skips a demo school, and
  the runbook names the worker's log. Checked on build 430ad054 (light mode): status bar, tab icons, driver screens,
  "Breakdown" and the driver's stop times pass; plain (non-bold) text still clipped ("07:0" on the parent trip
  timeline, the notification time, "Coming" for "Coming soon."), so every screen now uses one Text that names the
  Android font, and lint refuses react-native's Text. Verified by Shubham on build bd8e6f14 (2026-12-20, Android,
  light and dark mode): text, status bar, tab icons, camera prompt, sign-out, request timeout, driver and parent screens
- [x] M11.5 Staging login codes over WhatsApp until DLT SMS is live (human decision 2026-12-27, `/decide`; docs/02 A43):
  `SMS_PROVIDER=whatsapp` sends the OTP through Meta's free WhatsApp Cloud API test number (`graph.facebook.com/v24.0`,
  stdlib only, AUTHENTICATION copy-code template, code only) to ≤5 consenting testers on `WHATSAPP_ALLOWED_TO`; every
  other number, every failed call and every invite stays on the worker's stub log; refused outside local/staging
  (config + sender). Gates: `/hack` GO, `/verify` PASS (integration on two tenants), `/break` CLEAN — 970a25a, 8a98209,
  762a1cc. Turn-on is Shubham's: Meta app, verified testers, approved template, System User token in staging `.env`.
  `/break` SEV-2 follow-ups (not blocking): the OTP worker's per-batch `wg.Wait` caps a hung gateway at ~60 sends/min
  platform-wide and MSG91 doesn't drain response bodies — both carry to production SMS, fix before the first school;
  settle on `context.WithoutCancel` so a send that worked is recorded during shutdown

**Estimate (replanned 2026-12-18):** software M0–M6 is built. First comes **M11 staging**, so people can see the
portal and the apps while development continues. The long pole is the Rev R board: the PCB supplier's design and
quote, fab and assembly, bring-up and the 2-bus KSV pilot (M8R.7, M8R.21–M8R.25, M8R.8). The bench rig (M8R.20) lets
firmware start before the boards arrive. The server-side Rev R work needs no board. Registrations (docs/15) take 2–4
weeks and start now. The pilot needs production live on the edge server (M9.1); the full KSV install (M8R.9) follows
a passed pilot.

### M12 — Release 1.0 KSV Modules, Portal Completions & Staging Zero-2FA (human decision 2026-12-30, `docs/02 A45–A46`, `docs/09 V41`, full specs in `docs/16-release-1-modules.md`)
All 11 Release 1.0 modules/portal completions plus complete 2FA removal on staging. Every new tenant table uses `sf_app` forced RLS, composite FKs, zero `DELETE` grants, integer `money.Paise`, stdlib-only worker outbound HTTP, two-school integration tests, and `DESIGN.md` v2.1 (`62% / 38%` `SplitWorkspace` drawers, `deslop_scan.py` clean).
- [x] M12.0 **Staging: remove 2FA entirely (`docs/16 §0`, `docs/02 A46`)**: add `STAGING_DISABLE_2FA` (`true` in `infra/staging/.env.example`, `false` in `infra/.env.example`, hard-refused at startup whenever `APP_ENV != staging` or any non-demo tenant exists); disable WebAuthn passkey ceremony on `/admin` in staging in favor of direct seeded admin email + `DEMO_PASSWORD` login, ensure zero 2FA on school portal logins, and enable 1-step Parent/Student demo mobile login on staging without waiting on OTP codes **[review]** (done 2026-12-30: 4-layer `STAGING_DISABLE_2FA` + `DEMO_PASSWORD` production fence in `config.Validate`, `cmd/schoolfleet`, `adminauth`/`tenant/auth` constructors, and live `HasNonDemoTenant` + `POST /api/admin/schools` `403` guard; migration `00043_platform_sessions_staging_passkey_nullable.sql` with fail-closed `GetPlatformSession`; `GET /api/auth/config`, `POST /api/admin/auth/staging-login` with global failure limiter + seeded `admin@staging.sumarg.previasoftwares.com`, and 1-step `staging_direct` Parent/Student login on `is_demo` schools across `frontend/`, `mobile/`, `android/`, and `ios/`; `make schema-diff`, two-school `TestStagingZero2FA*` + walker integration tests, `deslop_scan.py`, and Carbon `/hack` `GO` + `/verify` `SHIP`/`PASS` passed)
- [x] M12.1 **Full School Settings (`FR-013`, `docs/16 §8`)**: expand `GET/PATCH /api/school/settings` and `/settings` beyond Student App toggles to edit approach window (`1–30 min`), delay threshold (`3–60 min`), speed limit (`20–80 km/h`), school weekdays, notification switches, SMS fallback, position (`7–90 d`) & photo (`1–90 d`) retention, and work-order approval/service defaults; optimistic lock + before/after `audit_log` + two-school tests **[deslop] [review]** (done 2026-12-30: migration `00044_school_settings_full.sql` + `docs/schema.sql` (`make schema-diff` clean) adds `notify_trip_started`, `notify_arrived_school`, `notify_delay`, `work_order_approval_paise`, `default_service_interval_{days,km}`, and `version`; wired all 3 notification switches end-to-end across `crew_trips.sql`, `crew_app.sql`, `trip_events.sql`, `taps.sql`, `platform/alerts.sql`, and `worker/alerts.go` + `calendar.sql` `SetSchoolDays` version bump; `PATCH /api/school/settings` adds partial updates, `409 settings_changed` optimistic lock, immediate `ShortenPhotoRetention`, and `before`/`after` `audit_log` diff; rebuilt `/settings` 5-card Cobalt/Navy workspace with ₹↔paise integer conversion & campus-admin read-only view; `TestSchoolSettingsFullTwoSchools` + `TestSchoolSettingsNotificationSwitchesTwoSchools` + `TestLateStops/notify_delay_off`, `make fw-test` `37/37`, `frontend` build, `deslop_scan.py`, and Carbon `/verify` `SHIP`/`PASS` + `/customer` `READY FOR SCHOOL PILOT` passed)
- [ ] M12.2 **One-Day Substitute Driver / Bus (`FR-089`), Void Wrong Boarding (`FR-048`) & Incident Photo Viewer (`FR-065`, `docs/16 §7 & §11`)**: `trip_substitutions` on `/trips` (single-trip driver/attendant/bus swap without editing the permanent route, same-campus + overlap `409`, licence/unit warnings, pre-send guardian count confirm, dynamic `vehicle_rosters` card-table swap, crew + guardian pushes); `POST /api/school/trips/{id}/boardings/{bid}/void` (`owner`/`admin`, required reason, `voided_*` + `audit_log`); `/incidents` photo viewer lightbox (`GET /api/school/incidents/{id}/photos/{idx}` with `nosniff`), resolved stop name on `/requests`, pre-send recipient counts on `/trips` cancel & `/announcements`, `> 128`-card bus roster warning, and `JOB-01` `off_road` skip **[opus] [deslop] [review]**
- [ ] M12.3 **Excel (`.xlsx`) & PDF Report Exports (`FR-068`, `docs/16 §11`)**: pure-Go stdlib OpenXML `.xlsx` (`archive/zip` + `encoding/xml`) and A4 `.pdf` table exporters alongside UTF-8 BOM CSV on `/reports` (`boardings`, `trips`, `alerts`, `incidents`, plus `fleet_compliance` `REP-005` and shared renderer for `M12.6–M12.10` reports), zero new dependencies, audited (`report.exported`) **[deslop] [review]**
- [ ] M12.4 **Bulk CSV/XLSX Importer (`FR-022`, `docs/16 §9`, consolidates `M9.2` + `MIG-005`)**: stdlib `.csv` + `.xlsx` importer (`/settings/import` + `migrate import`) with zero-PII row-level dry-run report (`docs/07 S18`), idempotent all-or-nothing transaction load on natural keys, stop geocoding when key present, shared validation parity with `onboarding/validate.py`, and templates covering core entities + student mobiles, vehicle stack/odometer/`vltd_device_id`, service schedules, spare parts, and student fee opening balances **[opus] [deslop] [review]**
- [ ] M12.5 **Previa Support View & Billing (`FR-077`, `FR-080`, `docs/16 §10`, consolidates `M6.5` & `M9.4`)**: 30-min non-renewable `InTenantReadOnly` Support View launched from `/admin/schools/:id` with required ticket reason, persistent portal read-only countdown banner, and dual `platform_audit_log` + tenant `audit_log` entries; replace `/admin/billing` placeholder with subscriptions & GST-inclusive invoices (`PS/{FY}/{n:05}`, `money.SplitInclusive`, draft/issue/paid/void + printable PDF); `/admin` installer unit-install check flow **[opus] [deslop] [review]**
- [ ] M12.6 **Maintenance & Work Orders (`FR-081`, `ROLE-12`, `docs/16 §1`)**: add portal role `maintenance_manager` (`maintenance` write; `transport_manager` view-only), forced-RLS `vehicle_odometers` (monotonic unless reason), `service_schedules` (date/km, `JOB-09` `07:00 IST` due-soon `7 d`/`500 km` & overdue alerts), and `work_orders` (`open → approved → in_repair ↔ checked → closed / cancelled`, 1-click open from failed inspection or `/incidents`, `off_road` affected-trip preview, repair cost history), `/maintenance` `62%/38%` `SplitWorkspace`, and `REP-007` Maintenance Cost report **[opus] [deslop] [review]**
- [ ] M12.7 **Spare Parts Inventory (`FR-082`, `docs/16 §2`)**: forced-RLS `parts` catalog & append-only `part_movements` (movement-only stock updates under row lock: receipt, work-order issue refusing `qty > stock` with `409 insufficient_stock`, return, reasoned count adjustment), one-time low-stock alert (`qty_on_hand <= reorder_level`), and `/maintenance/parts` workspace **[deslop] [review]**
- [ ] M12.8 **Bill Capture & Mistral OCR (`FR-083`, `docs/16 §3`)**: forced-RLS `maintenance_bills`, `≤ 10 MB` JPEG/PNG/PDF magic-byte upload (`SEC-006`, `nosniff`), `MISTRAL_API_KEY` + `MISTRAL_OCR_MODEL=mistral-ocr-latest` config, asynchronous `internal/worker` stdlib `net/http` Mistral OCR extraction (`https://api.mistral.ai/v1/ocr`, manual entry fallback when unconfigured/errored), side-by-side bill viewer + line-item editor on `/maintenance/bills` with tax-sum & duplicate `(supplier, bill_number)` warnings, and strict human confirmation gate (`to_check → confirmed / rejected` — zero stock or cost mutation until human confirm) **[opus] [deslop] [review]**
- [ ] M12.9 **Transport Fees (`FR-084`, `docs/16 §4`)**: forced-RLS `fee_plans`, `student_fees`, and append-only `fee_payments` in integer `money.Paise` (`owner`/`admin` only), bulk assign by route/class/list, offline payment recording (`cash`/`upi`/`bank_transfer`/`cheque`/`other`, unique non-cash ref + `Idempotency-Key`), numbered printable PDF receipt, reasoned reversal rows (`CALC-06`), due/overdue ledger on `/fees`, `≤ 1/week/student` guardian reminder push, and `REP-008` Fee Collection report **[opus] [deslop] [review]**
- [ ] M12.10 **Fuel & CO₂ — Speed & Bus-Stack Model (`FR-085`, `docs/16 §5`)**: `vehicles` bus-stack fields (`fuel_type`, `emission_norm` BS-III/IV/VI/EV, `stack_class` mini-van/light/standard/heavy, `gvw_kg`, `engine_cc`, `odometer_km`) + forced-RLS `fuel_entries` (portal form + CSV import), full-tank-to-full-tank `km/L` (`null`/blank when odometer missing, never `0`), speed-band × bus-stack CO₂ engine (`EF_base × M_stack × M_speed` weighting `< 15 km/h` idle/crawl, `15–55 km/h` cruise, and `> 55 km/h` high-drag/overspeed GPS fixes with clean `M_speed = 1.00` stack fallback pre-GPS) + CO₂ per student-trip, `/fuel` workspace, and `REP-009` report **[opus] [deslop] [review]**
- [ ] M12.11 **In-App Messaging (`FR-086`, `docs/16 §6`)**: forced-RLS `message_threads` & `messages` (`1..1,000` chars, `Idempotency-Key`) with 1 thread per student (child's active guardians ↔ campus transport desk) and 1 thread per crew member (crew ↔ campus transport desk), strict `BR-092` parent-driver isolation (`404` walked by scope walkers), unread counts, FCM push notifications, and `done` / auto-reopen workflow across Portal `/messages` and Mobile (`mobile/`, `android/`, `ios/`) **[opus] [deslop] [review]**

*(Once `M12.0`–`M12.11` are complete, advance `Current milestone` to `M9` starting at `M9.3` for importer-driven demo seed, security floor audit, store submissions, and KSV go-live hypercare.)*

## Definition of Done
1. Acceptance criteria restated and met; docs updated in the same commit.
2. Tests: two schools in every data-access test; host tests for firmware logic; simulator scenario for anything on
   the tap/live path.
3. `make lint test` (+ `make test-integration`, `make fw-test`) green.
4. `[review]` tasks reviewed; `[hw]` tasks have a bench log in the PR.
5. Ticked here; commit `<task id>: <what changed>`.
