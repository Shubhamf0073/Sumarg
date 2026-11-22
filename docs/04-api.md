# 04 — API contract

Base `https://sumarg.previasoftwares.com/api`. JSON, UTF-8, times RFC 3339 UTC, money integer paise, ids int64.
Machine contract = OpenAPI 3.1 built by huma from the Go handlers; `make gen-api` writes
`frontend/src/api/openapi.json` + TS types for the portal and the app *(Cargo)*. Keep this page and the code in step.

| Topic | Rule |
|---|---|
| Auth | Portal: cookie `__Host-sf_sid` + CSRF (writes carry `Origin` and `X-CSRF-Token` = cookie `__Host-sf_csrf`). Apps: `Authorization: Bearer <tenant_id>.<token>` **and** `X-Install-Id: <install_id>` on every request (device binding; no cookies, no CSRF). A portal token as bearer, or an app token as cookie → 401. Admin: `__Host-sf_admin` (passkey). |
| Errors | flat `{"code","message","request_id","fields"?}` (`fields` = `[{"path","message"}]`, validation errors only); out-of-scope ids → 404 `not_found` |
| Paging | `?limit=50&after=<cursor>` → `{items, next}` (limit+1) |
| Idempotency | Manual marks, incidents, SOS from the app carry `Idempotency-Key` |
| Live | Live endpoints are served from memory, `Cache-Control: no-store`, polled every 10 s only on live screens |

## Auth (all clients)
| Method | Path | Body → Result |
|---|---|---|
| POST | `/auth/login` | portal: `{school_code, mobile, password}` → cookie |
| POST | `/auth/app/pin` | driver/attendant: `{school_code, mobile, pin, install_id}` → `{token, user, school}` |
| POST | `/auth/app/otp` | parent step 1: `{school_code, mobile}` → 202 always (no oracle: unknown school/mobile, over the per-mobile or per-school limit — the SMS goes only to invited guardians, sent by the worker) |
| POST | `/auth/app/otp/verify` | `{school_code, mobile, code, install_id}` → `{token, client, guardian, school, read_only}`; 90-day session bound to the install, renewed on use; one per guardian per install |
| POST | `/auth/push-token` | parent/driver app session: `{platform, fcm_token, app_version}` → 204; the token moves to this session, the session's older tokens are retired; portal → 403; read-only session → 204, not stored |
| POST | `/auth/set-password` | portal staff, pre-session: `{token, password}` (token `<tenant_id>.<secret>` from the one-time link's `#fragment`; password 10–128 chars; Origin must be the portal's) → 204; the link is spent, other links for the user stop working, every session of the user ends, `audit_log` row; 410 `link_invalid` for a malformed/used/replaced/expired link or an inactive user; 429 shares the per-IP sign-in limit |
| POST | `/me/password` | portal staff session: `{current_password, new_password}` (10–128 chars) → 204; another client → 403; clears `must_change_secret`, ends the user's other sessions, spends their unused set-password links, `audit_log` row; a wrong current password, the backoff or the daily cap → 422 `current_secret_wrong` (claimed against the same per-user daily cap as sign-in); same as the current → 422 `value_invalid`; changed meanwhile → 409 `secret_changed` |
| POST | `/crew/me/pin` | driver/attendant app session: `{current_pin, new_pin}` (6 digits) → 204; another client → 403; otherwise as `/me/password` (the app shows the change screen while `must_change_secret` is set) |
| POST | `/auth/logout` · GET `/me` | logout → 204 (works for read-only sessions); `/me` → `{client, user?, guardian?, school, read_only}` |

Auth errors: 401 `bad_credentials` (one body for unknown school, unknown mobile, wrong secret, wrong kind of account, backoff), 401 `unauthenticated` (no/invalid/expired session), 403 `csrf_failed`, 403 `secret_change_required` (a driver-app session whose user still has an admin-set PIN, on anything but `/me`, `/crew/me/pin`, `/auth/push-token`, `/auth/logout`), 423 `school_closed`, 423 `tenant_read_only` (a write from a read-only session: suspended school or support view; services check it before any query via `auth.RequireWrite`), 429 `rate_limited` (per client IP on `/auth/app/otp*`: 30 requests / 60 verifies per 10 min; says nothing about the mobile) (cancelled school, shown only after the secret verifies).

## Parent app (`/parent`)
| Method | Path | Notes |
|---|---|---|
| GET | `/parent/home` | children, today's trips per child (status, boarded/alighted times), unread announcements — one call |
| GET | `/parent/children/{id}` | child card: routes, stops, guardians (names only), recent boardings (14 days) |
| GET | `/parent/live/{route_id}` | `{bus, at, lat, lon, heading, speed, next_stop, eta_my_stop, online}` — only while that child's trip runs, else 409 `no_trip` |
| GET | `/parent/trips/{id}` | trip timeline (stops passed, my child's board/alight, photo thumbnail link for own child) |
| GET | `/parent/boardings/{id}/photo` | own child only; X-Accel; expires with retention |
| POST | `/parent/absences` · DELETE `/parent/absences/{id}` | `{student_id, date, direction, reason}` |
| GET/POST | `/parent/requests` | stop change / pickup person / contact |
| GET | `/parent/notifications` | push history (30 days) |
| PATCH | `/parent/settings` | language, notification toggles per event |

## Driver / attendant app (`/crew`)
| Method | Path | Notes |
|---|---|---|
| GET | `/crew/today` | assigned trips with stops, students per stop (first name, class, photo thumb, absences, special-needs note) |
| POST | `/crew/trips/{id}/inspection` | checklist items → passed/failed |
| POST | `/crew/trips/{id}/start` · `/end` | sends TRIP_START/TRIP_END to the unit |
| POST | `/crew/trips/{id}/boardings` | manual mark `{student_id, kind, reason, qr?}` (Idempotency-Key) |
| POST | `/crew/sos` | `{trip_id?, lat, lon}` → critical alert |
| POST | `/crew/incidents` | multipart: fields + up to 4 photos |
| GET | `/crew/trips/{id}/live` | own bus position + next stop (unit data) |

## School portal (`/school`)
Dashboard (`GET /school/dashboard` — counts, open alerts, trips today, units online), live board
(`GET /school/live` — all buses of the user's scope), campuses, vehicles, crew, routes + stops (`PUT /school/routes/{id}/stops`
→ Routes API once), students (+ `POST /school/students/import` CSV/XLSX), cards (`POST /school/students/{id}/card`,
`DELETE …/card` with reason), guardians + invites (`POST /school/guardians/{id}/invite` → SMS + link), trips (list, detail,
cancel), boardings (void with reason), alerts (ack/resolve), incidents, absences, requests (approve/reject),
announcements, reports (`GET /school/reports/{kind}.csv?from&to&route`), settings, audit, users. All list endpoints
follow the paging rule; all writes are audited. Permissions and campus scope: docs/05 §2.

| Route | Permission | Notes |
|---|---|---|
| `GET /school/campuses` | `settings` or `transport` | paged by id; a campus user gets only their campus |
| `GET /school/campuses/{id}` | `settings` or `transport` | out of scope → 404 |
| `POST /school/campuses` | `settings`, all-campus user | `code` (`^[A-Z0-9]{2,8}$`; editable — only a lookup key for the onboarding CSVs, rows link by id), name, address, lat, lon, geofence_m (30–1000); taken code → 409 `duplicate` |
| `PATCH /school/campuses/{id}` | `settings`, all-campus user | body carries `version`; stale → 409 `campus_changed`; `is_active: false` while in use → 409 `campus_in_use`; a new lat/lon clears the stored path of every route on the campus and bumps their versions (recomputed on each one's next stops save) |
| `GET /school/vehicles` | `transport` | paged by id; a campus user gets only their campus's vehicles |
| `GET /school/vehicles/{id}` | `transport` | out of scope → 404 |
| `POST /school/vehicles` | `transport` | campus_id, reg_no (`^[A-Z]{2}[0-9]{1,2}[A-Z]{0,3}[0-9]{1,4}$`, the portal uppercases and drops spaces/hyphens; editable), label, make_model, seats (4–80), ownership `school`/`contractor` (+ contractor_name, required for a contractor, dropped for school), fitness/insurance/permit/puc expiry dates (optional), vltd_vendor, status `active`/`off_road`/`retired`; a campus user only on their campus (another → 404); taken reg_no → 409 `duplicate`; inactive campus → 409 `campus_inactive`; contractor without a name → 422 `value_invalid` |
| `PATCH /school/vehicles/{id}` | `transport` | every field + `version`; stale → 409 `vehicle_changed`; moving to an inactive campus, or an active vehicle on one → 409 `campus_inactive`; a campus user can't move it off their campus (→ 404) |
| `GET /school/crew` | `transport` | one row per driver/attendant user, paged by user id, with their compliance record (`record` left out until one is added); a campus user gets only their campus's crew |
| `GET /school/crew/{id}` | `transport` | a compliance record by its id; out of scope → 404 |
| `POST /school/crew` | `transport` | user_id (a driver/attendant in scope, else 404; a portal user → 409 `user_kind`; already has a record → 409 `duplicate`), licence_no (uppercased, spaces/hyphens dropped, `^[A-Z0-9]{6,20}$`), licence_expiry, badge_no, police_verified_on, medical_checked_on (dates), status `active`/`on_leave`/`left`; `kind` is the user's role; a driver without licence_no + licence_expiry → 422 `value_invalid` |
| `PATCH /school/crew/{id}` | `transport` | every field but user_id + `version`; stale → 409 `crew_changed` |
| `GET /school/routes` | `transport` | paged by id, with `stop_count`, `distance_m`, `has_path`; a campus user gets only their campus's routes |
| `GET /school/routes/{id}` | `transport` | out of scope → 404 |
| `POST /school/routes` | `transport` | campus_id, code (`^[A-Z0-9-]{2,12}$`), name, direction `to_school`/`from_school`, shift `regular`/`half_day`/`activity`, planned_start (`HH:MM`, IST), vehicle_id?, driver_crew_id?, attendant_crew_id?, is_active; a campus user only on their campus (another → 404); taken code + direction + shift → 409 `duplicate`; inactive campus → 409 `campus_inactive`; a vehicle/crew record not in the user's scope → 404; one on another campus than the route → 409 `assignment_campus` (crew with no campus serve any); a vehicle that isn't `active`, a crew record that isn't `active` or whose user is inactive, a driver slot holding an attendant (or the reverse) → 409 `assignment_invalid`. A driver's missing/expired licence is only flagged (docs/09 V15) |
| `PATCH /school/routes/{id}` | `transport` | every field + `version`; stale → 409 `route_changed`; same checks as create; a new campus or direction clears the stored path (recomputed on the next stops save); a new campus, a new direction or switching it off while an active student (transport) is assigned to it either way → 409 `route_in_use` (checked after the route row is locked; a student assignment holds it `FOR SHARE`) |
| `GET /school/routes/{id}/stops` | `transport` | the editor: `{route_id, version, direction, campus{lat,lon}, polyline?, distance_m?, stops[{id, seq, name, lat, lon, radius_m, planned_offset_s}], maps_key}` — active stops in order; `maps_key` is the referrer-restricted browser key (empty locally without one) |
| `PUT /school/routes/{id}/stops` | `transport` | `{version, stops[{id?, name, lat, lon, radius_m (20–300), planned_offset_s?}]}` (0–25, in route order) replaces the route's stops: `id` = keep that stop (another route's / unknown / repeated id → 422 `value_invalid`), none = new, left out = deactivated (students still assigned → 409 `stop_in_use`); stale route `version` → 409 `route_changed`. If the ordered positions changed (or no path is stored) the server calls Google Routes **once** (campus as destination `to_school`, origin `from_school`) → polyline, distance, every stop's `planned_offset_s` from the route start (sent offsets ignored); otherwise sent offsets override and there is no call. A failed/unconfigured call still saves, with no path and `routing_failed: true` (save again to retry). Same shape as GET back |
| `GET /school/students` | `transport` | paged by id; filters `q` (name contains, or admission no prefix), `route_id` (either direction), `status` (`active`/`left`); a campus user gets only their campus's students |
| `GET /school/students/{id}` | `transport` | out of scope → 404 |
| `POST /school/students` | `transport` | campus_id, admission_no (uppercased, `^[A-Z0-9/-]{1,20}$`), name, class_name, section, transport, to_route_id + to_stop_id, from_route_id + from_stop_id (each pair both or neither, else 422 `value_invalid`; dropped when `transport` is false), special_needs_note (≤ 300, crew only), status `active`/`left`, left_on (a `left` student: the sent date, else the stored one, else today; at most today IST; cleared when active); a campus user only on their campus (another → 404); taken admission no → 409 `duplicate`; inactive campus → 409 `campus_inactive`; a route not in the user's scope → 404; one on another campus than the student → 409 `assignment_campus`; an inactive route or one running the other direction → 409 `assignment_invalid`; a stop not on that route → 422 `value_invalid`, an inactive one → 409 `assignment_invalid` (route and stop are locked `FOR SHARE`, so a stops save removing the stop either sees the student → `stop_in_use` or retires the stop first). Campus and assignment checks run for an `active` student only |
| `PATCH /school/students/{id}` | `transport` | every field + `version`; stale → 409 `student_changed`; same checks as create, for the values that changed (all of them when the student becomes active again); a campus user can't move a student off their campus (→ 404) |
| `GET /school/students/{id}/guardians` | `transport` | student out of scope → 404; `{items[{guardian{id, name, mobile, language, app_enabled}, relation, is_primary, can_pickup}]}` — the student's current guardians, primary first |
| `PUT /school/students/{id}/guardians` | `transport` | `{guardians[{mobile, name, language, relation, is_primary, can_pickup}]}` (0–6, distinct mobiles, at most one primary, else 422 `value_invalid`) replaces the student's guardians (the student row is locked first): a new mobile makes a guardian with that name/language; a mobile the school already has links that guardian as stored (name/language change only via `PATCH /school/guardians/{id}`) — but if they aren't already this student's guardian and the typed name differs (ignoring case and spacing), the save is refused with 409 `guardian_exists` (message: `<mobile> is <stored name>` for each) unless that entry has `link_existing: true`, so a mistyped number matching another family's isn't linked silently; left out = unlinked (kept, `is_active` false — no DELETE). `can_pickup` = may receive the child at the drop stop. Returns the list as GET. Accepted: guardians are school-wide (one per mobile), so a campus user who types a mobile known on another campus links that guardian and sees their name, and a guardian linked on several campuses can be renamed by each campus's users (login changes need a school-wide user); a guardian with no current links can still sign in and sees no children |
| `GET /school/guardians` | `transport` | paged by id; `q` (name contains, or mobile prefix); each with `children` (count of current links in scope); a campus user gets only guardians currently linked to a student of their campus |
| `GET /school/guardians/{id}` | `transport` | out of scope → 404; with `children[{student_id, name, admission_no, relation, is_primary, can_pickup}]` (in scope only) |
| `PATCH /school/guardians/{id}` | `transport` | name, mobile, language, app_enabled + `version`; stale → 409 `guardian_changed`; taken mobile → 409 `duplicate`; a new mobile or switching the app off ends the guardian's sessions in the same transaction; a campus user may change a guardian's mobile or app access only while the guardian has no current link on another campus (→ 403 `forbidden`, checked again in the UPDATE) — else linking a known mobile and moving it to their own number would take over that parent's login |
| `POST /school/guardians/{id}/invite` | `transport` | out of scope → 404; app access off → 409 `app_disabled`; queues the invite SMS (DLT invite template: school short name, school code, `https://<domain>/i/<school code>`) in the outbox, at most one per guardian per IST day (dedupe `invite:<guardian id>:<date>`); 202 `{path: "/i/<school code>", queued}` — `queued` false when one already went today. The link carries the school code only (no per-guardian token), so it is the same for every parent; audited without the mobile. The worker sends invites after login codes, skips demo schools, and skips (`invite template not configured`) while `SMS_DLT_TEMPLATE_INVITE` is empty |
| `GET /school/users` | `settings` | staff and crew, paged by id, with `secret_set` (the user has set their own password/PIN); a campus user gets only their campus's users |
| `GET /school/users/{id}` | `settings` | out of scope → 404 |
| `POST /school/users` | `settings` | name, mobile (`^[6-9][0-9]{9}$`), email?, role, campus_id? (owner → none; a campus user only on their campus, never all-campus → 404) → 201 `{user, link?{url, expires_at}, pin?}`: portal roles get a one-time set-password link, crew a 6-digit PIN — each shown once; a role above the caller's → 403 `forbidden`; taken mobile → 409 `duplicate`; inactive campus → 409 `campus_inactive` |
| `PATCH /school/users/{id}` | `settings` | name, mobile, email, role, campus_id, is_active + `version`; stale → 409 `user_changed`; editing or making an owner needs an owner (→ 403); own role/campus/active → 403 `forbidden`; portal ↔ crew role → 422 `role_family` (add a new user); driver ↔ attendant moves the crew record's `kind` with it, and making an attendant whose record has no licence a driver → 422 `licence_required`; demoting or deactivating the last active owner → 409 `last_owner`; deactivating ends the user's sessions and spends their links; reactivating drops the old secret and returns a new `link` (portal) or `pin` (crew) |
| `POST /school/users/{id}/password-link` | `settings` | portal user: new one-time link (older ones spent) → 201 `{url, expires_at}`; crew or inactive → 409 `user_kind` |
| `POST /school/users/{id}/pin` | `settings` | crew: new 6-digit PIN shown once → 201 `{pin}`, must change it, failure counters cleared, sessions ended; portal or inactive → 409 `user_kind` |

## Admin (`/admin`, platform pool)
Auth (passkeys only: `POST /api/admin/auth/enrol/{begin,finish}` with the one-time link's token, `POST /api/admin/auth/login/{begin,finish}` (discoverable), `POST /api/admin/auth/logout`, `GET /api/admin/me`; writes need Origin + `X-CSRF-Token` = `__Host-sf_admin_csrf`) · schools: `POST /api/admin/schools` (onboarding wizard, one save: `{school, campuses[1–20], settings, owner, package}` → 201 `{id, code, onboarding_stage, period_end, campus_ids, owner_link{user_id, url, expires_at}}` — the link is shown once; 409 `code_taken`, 422 `campus_code_duplicate` / `agent_invalid` / `date_invalid`), `GET /api/admin/schools?after=` (board, 200 per page, `next` cursor), `GET /api/admin/schools/{id}` (details, campuses, owner/admin logins with `password_set`, active package), `PATCH /api/admin/schools/{id}/onboarding` (`{from_stage, stage, go_live_on?}`; stages may move back; 409 `stage_changed` if the stage moved meanwhile; 422 `stage_live` for leaving `live`; to `live` stores at most today IST in the same statement — no date or a future one → today, a past one kept), `POST /api/admin/schools/{id}/users/{user_id}/password-link` (new one-time link, older ones spent; another school's user → 404), `DELETE …/password-link` (cancel the unused links, no new one → 204), `POST /api/admin/schools/{id}/users/{user_id}/deactivate` (owner/admin login off, its sessions ended and links spent → 204; 409 `user_inactive`), `POST …/reactivate` (back on with an unusable password + a new one-time link → 201 `{user_id, url, expires_at}`; 409 `user_active`). Wizard constraint backstops: 409 `duplicate`, 422 `mobile_invalid` / `value_invalid`. GETs run in a READ ONLY platform tx. Roles: write = superadmin, support; read = also billing, installer. Every write → `platform_audit_log` with `tenant_id` · billing (roles: billing, superadmin): `PATCH /api/admin/schools/{id}/status` (`{from_status, status, reason?}`; allowed: trial → active/cancelled, active → past_due/suspended/cancelled, past_due → active/suspended/cancelled, suspended → active/past_due/cancelled; cancelled is final; suspended/cancelled need a reason; 409 `status_changed` if it moved meanwhile, 422 `status_transition` / `reason_required`; suspending stamps `suspended_at` + `suspend_reason`, leaving clears them, cancelling stamps `cancelled_at`; sessions see it on their next request — the portal asks for the school code before a cancel), `PATCH /api/admin/schools/{id}/package/{package_id}` (active package: `{version, period_start, students_committed, price_per_student_paise}` → the package with `period_end` = start + 12 months − 1 day and the next `version`; the school's price follows; 409 `package_changed`, another school's package → 404; audited with before/after) · subscriptions · invoices (draft/issue/paid/void)
· agents + commissions · units (provision, allocate, install, replace, retire, send command, status history) ·
firmware releases (upload signed image, channel, staged rollout %, rollout report) · support view · dashboard
(schools, units online, alerts/day, data per unit) · platform audit.

## Units
Units never call HTTP except OTA downloads from `https://devices.<domain>/fw/…`. Everything else is MQTT (docs/13).
