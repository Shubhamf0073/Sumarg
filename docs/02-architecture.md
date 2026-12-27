# 02 — Architecture and decisions

## 1. System

```
 Bus (per vehicle)                         Shared VPS (4 vCPU / 8 GB, with Previa Cargo)          People
 ┌───────────────────────────┐   MQTT/TLS  ┌──────────────────────────────────────────────┐
 │ SB unit (ESP32-S3)        │────:8883───▶│ ingest  `schoolfleet serve --mode=ingest`    │
 │ 4G · GNSS · RFID · camera │  DNS-only   │   embedded MQTT broker (mochi) + pipeline    │
 │ SOS buttons · SD journal  │  host       │   positions · taps · photos · SOS · status   │
 │ OTA A/B, secure boot      │◀─HTTPS /fw/─│ Nginx (devices.<domain>, Let's Encrypt)       │
 └───────────────────────────┘             │                                              │
  (school's AIS-140 tracker stays          │ api     `--mode=api`  /api, /api/admin       │◀── Cloudflare ── portal (web)
   for the RTO — A29)                      │ worker  `--mode=worker` push/SMS, retention,  │◀── Cloudflare ── parent + driver app
                                           │         partitions, invoices, offline checks │      (Expo, Android + iOS)
                                           │ Postgres 17 (forced RLS) · files on disk      │──▶ FCM (push) · SMS gateway (OTP)
                                           └──────────────────────────────────────────────┘──▶ Google Routes (route setup only)
```

Live path: unit publishes a fix every 10 s while moving → ingest validates, stores the raw row (daily partition),
updates its in-memory live map, `NOTIFY sf_live` (same transaction) → api keeps the same map in memory → parent app polls
`/api/parent/live/{route}` every 10 s while the tracking screen is open (one scope query under RLS + a map lookup).
`vehicle_live` is written at most every 30 s; after an api start or a lost LISTEN connection each school warms the
api's map from it on its first live request, in that request's tenant transaction (the api never reads across schools).

Trip path (M4.2): a trip started or ended in the driver app, by the unit's `TRIP_START`/`TRIP_END` or by the worker
sends `NOTIFY sf_trips` in its transaction → ingest (one platform-pool LISTEN connection) runs its trip follow-up at
once (and every 10 s): queues the unit's `TRIP_START`/`TRIP_END` and wakes the downlink to send it, then re-checks the
bus's `no_trip` taps the started trip now takes (one transaction per tap); for trips just completed it marks the
stops never reached as skipped and raises `not_dropped` (M4.3b; once a minute it rescans the last 36 h, since a unit's
late `TRIP_END` carries its own, older end time). The app never writes `unit_commands`
(human decision 2026-12-08: ingest queues the command, no grant/ADR).

Time alerts (M4.3b): the worker checks every minute, for every school in one statement each, `late_start`,
`unit_offline` and `delay` (the latter with `internal/shared/eta`, as the apps show it, plus the parents' `delay`
rows); a high alert queues its staff pushes in the same transaction.

Tap path: card tap → unit decides board/alight locally (instant beep + first name on the display) → journal →
`TAP` event + photo → ingest re-checks against the trip and roster → `boardings` row + `notifications` rows in one
transaction → worker sends FCM pushes ("Aarav boarded Bus 12 at 7:42 at Maple Street").

## 2. Decisions (ADR log)

Changing a row = edit this table first with the reason. Dependencies only from `.agents/approved-deps.txt`.
Rows marked *(Cargo)* are the same decision as Previa Cargo, kept identical so both products share code and habits.

| # | Area | Decision | Why | Rejected |
|---|---|---|---|---|
| A1 | School portal | React 19 + Vite + TS 5.9, React Router, TanStack Query, demo CSS ported *(Cargo)* | Demo is the spec | Next.js |
| A2 | **Mobile** | **One Expo (React Native) app** for Android + iOS with two experiences (parent, driver/attendant) chosen at login; expo-router, TanStack Query, openapi-fetch with types generated from the same OpenAPI as the portal, `react-native-maps` (Google provider), `expo-notifications` (native FCM/APNs tokens), `expo-secure-store` for the session. EAS builds | One codebase ≈ half the work of Kotlin + Swift; same TS types and query patterns as the portal; native map + push | Two native apps (2× effort; planned earlier, user chose one codebase 19 Nov); PWA (weak iOS background push) |
| A3 | API contract | Code-first OpenAPI 3.1 with huma v2 on chi; generated TS for portal **and** app *(Cargo)* | One source of truth | Hand-written types |
| A4 | Backend | Go 1.27, one binary `schoolfleet serve --mode=api\|worker\|ingest\|all` + `migrate`; pgx + sqlc, goose, slog via `platform/obs` *(Cargo)*. Three containers in production | Small RAM on a shared box; ingest restarts don't touch the API | Python; separate microservices |
| A5 | Database | PostgreSQL 17; positions in **daily partitions** dropped after the longest school `position_retention_days` (default 30; a school with a shorter one has its older rows deleted — M3.7); trips keep a simplified path forever | ~70k fixes/school/day; dropping a partition is free, `DELETE` is not | TimescaleDB/PostGIS (Previa Fleet's choice — more ops on a shared box; not needed for point-in-radius maths) |
| A6 | Background work | `notifications` table as the outbox + worker (SKIP LOCKED, backoff) *(Cargo pattern)* | Atomic with the boarding row | Redis/queues |
| A7 | **Device link** | **MQTT 3.1.1 over TLS :8883**, protocol **v1 from Previa Fleet** (topics `v1/t/{tk}/d/{id}/…`, JSON, QoS 1, persistent sessions, retained config/status) + Sumarg event kinds and a photo topic (docs/13) | Persistent connection: ~22 MB/month for positions vs. TLS handshakes per HTTPS post; server can push config/OTA; shared with Previa Fleet firmware | HTTPS polling (data + battery); raw TCP |
| A8 | **Broker** | **Embedded broker in the ingest process** (`mochi-mqtt/server/v2`): auth hook = argon2id check of the unit secret (cached per connection), ACL hook = own topics only, publish hook → pipeline. Same topics as EMQX would use, so moving to EMQX later changes no firmware | One process instead of EMQX (≈ 300 MB+ RAM) + auth webhook; device auth lives in our code and DB | EMQX (Previa Fleet's choice — right for a dedicated box, heavy on a shared one); Mosquitto + plugin |
| A9 | **Attendance** | **Superseded by A33 (2026-12-18):** **RFID tap (13.56 MHz card) + a photo per tap** from the unit's camera, stored `photo_retention_days` (default 30). Board/alight decided on the unit for instant feedback, re-checked by the server. Manual mark (and QR on the ID card) in the driver app when a card fails. No face recognition, no biometric templates | Cheap, fast (40 children in minutes), works on ESP32-S3; photo deters card swapping; no biometric consent burden (DPDP) | Face recognition (stronger hardware, parental biometric consent, accuracy with small children) — Phase 3 option on the stored photos |
| A10 | Notifications | Push via **FCM HTTP v1** for Android and iOS (APNs key uploaded to Firebase), sent by the worker; SMS only for OTP and optional fallback (DLT-registered gateway) | FCM is free; one sender path. iOS registers an FCM token (Firebase iOS messaging SDK in the app, M5.3), not the raw APNs token (human decision 2026-12-16) | Expo push service (extra third party for children's data); WhatsApp (per-message cost, template approvals) |
| A11 | Files | Local disk under `<tenant_id>/…`, API authorises → Nginx X-Accel *(Cargo)*; photos expire by `files.expires_at` | No object-store cost at this size | S3/R2 live storage |
| A12 | **Maps** | **Zero-key OpenStreetMap default** in the web portal (`frontend/src/shell/osm-map.tsx`) and Expo app (`mobile/src/ui/osm-map.tsx`, explicit User-Agent + attribution, zero extra npm deps) and built-in **Apple MapKit** on native iOS (`ios/`); optional Google Maps JavaScript / Android Maps SDK when `GOOGLE_MAPS_BROWSER_KEY` / `ANDROID_MAPS_API_KEY` is supplied, plus Routes API once when stops change (route polyline + planned offsets). ETA computed by us from learned stop-to-stop times — no per-trip API calls | ₹0 map rendering on staging and pilot day-1 with zero Google Cloud billing card requirement; ETA without per-request cost | Paid map APIs per poll; Mapbox |
| A13 | Runtime | Docker Compose behind host Nginx *(Cargo)*; separate compose project and Postgres container from Cargo on the same box | Independent deploys/restores per product | Shared Postgres between products (tighter coupling) |
| A14 | Edge | `schoolfleet.<domain>` proxied by Cloudflare (Full strict); **`devices.schoolfleet.<domain>` DNS-only** (grey cloud) for MQTT :8883 and OTA downloads, Let's Encrypt cert, ISRG Root X1 pinned in firmware | Cloudflare proxies HTTP only (Spectrum for TCP is paid) | Cloudflare Spectrum; self-signed device CA (Phase 2 option for mutual TLS) |
| A15 | CI/CD | GitHub Actions: Go lint/test/integration, portal + app typecheck, `pio test -e native` + `pio run`, image to GHCR, SSH deploy; EAS for app builds *(Cargo + firmware)* | | |
| A16 | Logging | slog JSON with redaction; unit `status` messages + last-seen drive the "unit offline" alert *(Cargo)* | | |
| A17 | Lint | golangci-lint with depguard architecture rules *(Cargo)*; Biome; `-Wall -Wextra -Werror` for firmware logic | | |
| A18 | Tests | Go integration with two tenants; firmware logic on the host; **device simulator** (from Previa Fleet `tools/simulator`) drives virtual buses over MQTT for end-to-end tests | Hardware-free testing of the whole tap→push path | |
| A19 | Tenancy | Shared schema + composite FKs + forced RLS; tenant = school organisation, campuses inside *(Cargo)* | | |
| A20 | DB roles | `sf_owner` / `sf_app` / `sf_platform`; pools refuse the wrong role. SECURITY DEFINER only: `tenant_by_code`, and the two partition-maintenance functions (owner-run DDL for the worker) | | |
| A21 | Staff auth | Portal: school code + mobile + password, server sessions *(Cargo A9/A27)*. Driver/attendant app: school code + mobile + 6-digit PIN, session bound to the app install | Drivers share phones rarely; PIN is usable at 6:30 am | OTP for drivers (SMS cost, flaky mornings) |
| A22 | **Parent auth** | School code (from the school's invite link/QR) + mobile + **SMS OTP** (6 digits, 5 min, 5 tries, HMAC-stored) → 90-day session bound to the app install, renewed on use. A parent with children in two schools adds the second school in the app (separate session) | No passwords for thousands of parents; ~2 OTPs/parent/year | Passwords; cross-tenant mobile lookup (oracle, ambiguity — A27 in Cargo) |
| A23 | Unit identity | Unit uid `SB-XXXXXX` from the ESP32 MAC; 32-char random secret generated at provisioning, stored in **encrypted NVS**, argon2id hash in `bus_units` (Previa Fleet `devicesecret`) | Revocable per unit; no shared keys | One fleet-wide key; X.509 per unit (Phase 2 option with flash encryption) |
| A24 | Superadmin | Passkeys only, `/admin` lazy chunk, platform pool *(Cargo)*; plus unit inventory, provisioning, firmware releases, agents and commissions | | |
| A25 | **Firmware** | **Superseded by A35 (2026-12-18) for the module and the journal's storage; the rest stands.** ESP32-S3 (N16R8), **PlatformIO, Arduino-ESP32 3.x as an ESP-IDF 5 component** (Previa Fleet's toolchain); FreeRTOS tasks; journal-first storage on SD; A/B OTA with rollback, images signed (ECDSA P-256) and verified on the unit; **Secure Boot v2 + flash encryption** at provisioning (docs/14) | Reuses the team's Arduino code style while getting IDF security features | Pure Arduino precompiled (no secure boot control); ESP-IDF only (slower for the team) |
| A26 | **Hardware** | **Superseded by A33 (2026-12-18)** for the units we build; kept for the bench history. No prior design exists, so three steps: **SB-P0 bench** (Waveshare ESP32-S3-SIM7670G-4G dev board + reader + display + buttons on wires) for firmware now → **SB-C1 carrier** (the same Waveshare board on a 2-layer carrier PCB we design: automotive power, protected inputs, harness/panel connectors) for the first schools → **SB-R1 integrated** 4-layer board once SB-C1 has field data (docs/12) | First PCB has no modem/RF layout, so it can be designed in ~2 weeks and work first time; schools start on hardware we control | Custom integrated board first (RF risk, months); dev board in a box (no automotive protection) |
| A27 | Tenant before RLS | Token `<tenant_id>.<token>` for portal cookie and app bearer token; school code at login *(Cargo A27)* | | |
| A28 | App experiences | One app binary; the session's principal (guardian vs crew user) decides the tab set | One store listing, one review | Two apps |
| A29 | **AIS-140** | **Superseded by A34 (2026-12-18):** the bus's AIS-140 tracker stays and is now our source of position (not SOS — Phase 1 has none). Phase 1: our unit is an **add-on**; the bus keeps its certified AIS-140 tracker for the RTO. The SB-R1 design stays **AIS-140-ready** (NavIC GNSS, ≥ 4 h battery, tamper input, wired emergency buttons, second-server reporting in firmware) so certification (ARAI/ICAT type approval + state backend tie-ups) can follow as Phase 3 (docs/12 §6) | Certification takes months and lakhs; schools already have trackers | Certifying before launch |
| A30 | Children's data | *(2026-12-18: no boarding photos any more — A33.)* Previa is the school's **data processor**; processing limited to location during travel and boarding events/photos for safety (DPDP Rules 2025, Fourth Schedule exemptions for schools and their transport). Short retention, first-name-only on the unit, no ads/analytics SDKs in the app, DPA with each school (docs/07 §3) | Lawful basis without collecting parental consent for location; least data | Tracking outside trips; third-party analytics |
| A31 | **PCB tooling** | **KiCad 10** (open source, `kicad-cli` for ERC/DRC/exports in CI). A human designer owns the KiCad files; Claude reviews **exports** (netlist summary, pin table, ERC/DRC JSON, BOM) via `/hw-design-review` and never edits KiCad sources (hook-blocked) | Free, scriptable, any freelance designer knows it; reviews cost few tokens | Altium/EasyEDA (licence or lock-in); code-first PCB tools (atopile/SKiDL — team unfamiliar, layout still manual) |
| A32 | **Agent commission** | Paid on the first package **and every renewal** (`commission_mode = 'recurring'`), on paid invoices only, never negative (docs/10 §5) | Agent stays engaged in renewals and collections | First-year-only (cheaper, decided against on 20 Nov) |
| A33 | **Boarding unit Rev R** (human decision 2026-12-18, final product) | **Tapless UHF**: one 2-layer board of modules — ESP32-S3-MINI-1-N8, R300 UHF RFID reader (865–867 MHz, UART) time-shared over an SP4T switch to **4 antennas** (door + 3 on the cabin ceiling), SIMCom A7670C LTE Cat-1, LIS3DH accelerometer + ignition line (stopped/moving without GPS), door pod (green LED + "scan now" button), buzzer, tamper switch, bus-battery power. **No GNSS, no SOS buttons, no camera, no backup cell.** Students carry passive UHF cards (EPC, Impinj M730/M750 or NXP UCODE 8/9) on a lanyard. The unit runs door watch at stops and a 12 s cabin scan after every stop, keeps one state per card per trip (OUT / AT_DOOR / IN) and sends only changes; the **server** reconciles door events with the scans (docs/05 §3) and stays the authority. Events journal in flash for 7 days and upload exactly-once over MQTT/TLS (A7 unchanged). Build B ≈ ₹5,160 per unit before GST (32 units for KSV: 30 buses + 2 spares); pilot on 2 buses first. Source: "Sumarg Boarding Unit Rev R — Device Sheets and Parts Review" (2026-12-16) | No tap queue at the door (30–35 children board at once); after-stop scans catch missed door reads and children left on the bus; ₹1,490 cheaper than Rev B with GPS + SOS; the buses already carry a certified tracker | 13.56 MHz tap + photo (A9: slow queue, camera cost); door-only UHF (can't scan the cabin); 33 dBm Impinj reader (build C, ₹12,344 — only if the pilot misses > 1 card in 50); no 4G (alerts only at campus Wi-Fi) |
| A34 | **Position and stops from the bus's tracker; no SOS in Phase 1** (human decisions 2026-12-18) | The GPS tracker already fitted in each bus (AIS-140, its own SIM) is the source of position, speed and stop arrival, read from **its vendor's API** by our worker (polling or webhook — per vendor; the API is expected soon, docs/09 V17). Positions land in `positions` / `vehicle_live` as today. **Until that API is live, Rev R schools get no parent live map, no ETA / "approaching" pushes and no stop names** ("boarded" / "dropped" without the stop). **SOS is dropped entirely in Phase 1**: no unit buttons, no tracker SOS, and the crew app's SOS button and the portal siren are hidden. The unit only knows stopped/moving (accelerometer + ignition) and never sends GNSS fixes. Outbound HTTP to the vendor stays in the worker, never in a request (AGENTS.md invariant 9) | One GPS per bus; no second antenna and no duplicate cost; the RTO-certified device is the legal record anyway | Our own GNSS on the unit (Rev B); reading the tracker over a serial cable (revisit if the vendor offers it, which would also let us drop the unit's modem); an SOS path in Phase 1 (human decision) |
| A35 | **Rev R firmware target** (follows from A33, 2026-12-18) | ESP32-S3-MINI-1-N8: 8 MB flash and **no PSRAM**; events journal in a flash partition for 7 days (A33) — no SD card. PlatformIO + Arduino-ESP32 on ESP-IDF, FreeRTOS tasks, A/B OTA with rollback, signed images, Secure Boot v2 and flash encryption stay as A25. Config decoding must fit internal RAM (M4.2b measured a ~116 KB ArduinoJson arena for the largest config on the host). A new `HW_REV` and PlatformIO env; pins only after bench measurement (invariant 8). Partition table and config caps are set in M8R.21 and M8R.6 | The module and storage are named in A33; A25 assumed the N16R8 dev board with SD and PSRAM | Keeping the N16R8 + SD design (A25 boards, superseded by A33) |
| A36 | **Staff alerts in the app and the portal** (human decision 2026-12-18; extends A28) | Owners, admins and transport managers sign in to the same app (a third tab set chosen by the session's principal) and get push for high/critical alerts and the alerts inbox (human decisions 2026-12-21, M8R.27: the app session reaches the alerts inbox only — permission `staff_alerts`, not all of `live` — and lasts 7 days from sign-in like the portal's, not renewed); the portal shows a notification bell with unread alerts and a sound for high/critical ones (human decisions 2026-12-21, M8R.28: unread = open, not acknowledged; one chime per new alert, not repeated — docs/05 §4). Closes the M4.5 open item (staff pushes were skipped: no staff app tokens) | Safety alerts such as a child left on the bus must reach a phone, not only an open portal tab | Portal only; SMS/voice to staff (DLT templates, per-message cost) |
| A37 | **Hosting** (human decision 2026-12-18; replaces the shared-VPS plan of 06 §1 and V10) | **Production on Previa's in-house edge server** (Lenovo ThinkEdge SE100, x86-64), Docker Compose, deployed by pushing tagged images (CI → private registry → `docker compose pull && up -d`). **Staging with the same compose, demo data only: for now on Shubham's MacBook** (Docker + a Cloudflare Tunnel, no open ports, up only while the Mac is on), later a Hostinger KVM 1 VPS in India (human decisions 2026-12-18, docs/09 V36; the Oracle free tier's sign-up failed). Public reachability, power and backups of the edge server: docs/09 V32–V34 | Previa's own hardware, no monthly server bill for production; staging costs nothing until it moves to the VPS | Shared GoDaddy/E2E VPS beside Previa Cargo (06 §1 as written); Firebase/Supabase for staging (static hosting / database only, no place for the Go services or MQTT) |
| A38 | **Driver's phone position for the automatic trip end** (human decision 2026-12-18; narrows A34) | While a trip runs, the crew app sends the phone's precise GPS position to `POST /api/crew/trips/{id}/positions`, also in the background with the screen locked ("always allow", docs/09 V39); stored strictly apart from bus tracker fixes in forced-RLS `trip_crew_positions` (`sf_app` append-only `SELECT, INSERT`), used only to see that the bus is back inside the campus geofence together with an empty cabin scan to end the trip automatically (08 M8R.29, M8R.30). Never feeds `positions` or `vehicle_live`; the bus tracker's vendor API stays the live-map source (A34). Purged with `positions` on `position_retention_days` (07 §3) | The Rev R unit has no GNSS and the vendor API isn't live; the phone is already on the bus; table separation prevents phone GPS from polluting live maps | Ending trips only by hand or at 00:30; mixing phone fixes into `positions` |
| A39 | **Brand identifier boundary & two-tier optical brand asset pipeline** (human decisions 2026-12-27, `/decide`) | Internal code, DB roles, unit UIDs and wire topics remain permanently brand-agnostic (`schoolfleet`, `sf_*`, `SB-XXXXXX`, `v1/t/{tk}/d/{id}/…`). External product identifiers (`sumarg.previasoftwares.com`, `devices.sumarg.previasoftwares.com`, `com.previasoftwares.sumarg`, WebAuthn RP ID, DLT templates) stay **Sumarg** (store title **Sumarg: Campus & Bus Safety**) and lock permanently at gate `G-BRAND-LOCK` after the IP India Classes 9 & 42 search (docs/09 L3) and before production unit NVS provisioning (`M8R.7`/`M8R.24`) or `docs/15` store/DLT filings. Brand icon assets split into two optical tiers gated on Founder + COO visual sign-off (08 M8R.31, parked): **(1) Master Tactile App & Web Hero Icon** (`1024×1024` iOS `AppIcon.appiconset` light/dark/tinted PNGs, Android adaptive foreground/background layers, `apple-touch-icon.png`, `mobile/assets/`, web hero mark) crafted with Apple-HIG tactile dimensionality, optical curvature, and a warm reassuring safety palette (free of `< 2 KB` stencil caps and harsh `#D4FF24` Acid Lime); and **(2) Distilled Monochrome System Glyph** (`docs/brand/logomark.svg`, text-free `< 2 KB` 1-color silhouette derived downstream from Tier 1) strictly for `24dp` Android FCM `ic_stat_notify`, `16px` favicon, and 1-color UHF PVC card / enclosure stamp — zero new runtime dependencies and zero firmware bytes | Separates consumer home-screen visual appeal from `24dp` OS notification stencil constraints while protecting unit NVS/store/passkey immutability | Forcing flat 3-polygon data-table stencils onto consumer store icons; blind AI raster dumps; renaming internal `schoolfleet`/`sf_*` symbols |
| A40 | **Multi-institution generalization (`school` \| `university` \| `trust`) & 4th mobile role (`student`)** (human decision 2026-12-27, `/decide`; extends A22, A28, A30) | Sumarg serves K-12 schools, colleges/universities, and multi-campus trusts on one multi-tenant schema. Wire paths (`/api/school/*`), SQL identifiers/enums (`school_days`, `to_school`, `from_school`, `arrived_school`), JSON wire keys (`school_code`), and `sf_*` roles remain frozen for zero migration/client breakage; `tenants.institution_kind` (`'school'\|'university'\|'trust'`, default `'school'`) + widened higher-ed `tenants.board` (`'UGC'`, `'AICTE'`, `'state_university'`, `'autonomous'`) drive a 6-token post-login `en`/`gu`/`hi` dictionary while store/pre-login/DLT copy stays institution-inclusive (**Sumarg: Campus & Bus Safety**, `"Campus / Institution Code"`). Students authenticate as a 4th app role (`client = 'student_app'`, `/api/student/*`, `sessions.student_id bigint` composite FK to `students`) via role-scoped anti-oracle SMS OTP (`otp_challenges.scope = 'student'`, shared per-mobile hourly SMS rate limit) **only when** `tenant_settings.student_login_enabled = true`, `students.app_access = true`, `students.status = 'active'`, and `students.transport = true` (`UNIQUE (tenant_id, mobile) WHERE mobile IS NOT NULL AND app_access = true AND status = 'active'`). `/api/student/*` runs on `sf_app` and enforces strict self-only `404` scope (`principal.StudentID`, assigned `to_route_id`/`from_route_id`, live map gated on running trip + `features.live_location`), excludes stop/pickup `requests`, gates self-absence (`absences.by_student`) behind `tenant_settings.student_self_absence` while atomically co-notifying any linked `student_guardians` in the same tx, revokes live `sessions_student` immediately when `app_access` or `status` is disabled, and exposes an anti-screenshot live-clock Digital Campus Bus Pass (08 M8R.32, M8R.33, M8R.36) | Unlocks 40–50-rider university fleets (`82%` margin at ₹1,000/student/yr) and mixed trusts like KSV without breaking v1 APIs or triggering Play/App Store minor-account / DPDP §9 pitfalls on K-12 schools | Renaming `/api/school/*` or SQL enums; unscoped `otp_challenges` or global `UNIQUE (tenant_id, mobile)` on `students`; allowing un-gated minor self-registration or silent self-absence without parent co-notice |
| A41 | **Interactive operational dashboards & zero-dependency visual primitives** (human decision 2026-12-27, `/decide` + `/redesign`) | Web portal (`/dashboard`, `/live`, `/trips`, `/fleet`, `/routes`, `/students`) and 4-role mobile apps (`parent`, `student`, `crew`, `staff` across `mobile/`, `android/`, `ios/`) deliver interactive command-center UX (clickable KPI filter tiles, trip & rider accountability rings, 30-min IST boarding activity bars, `DR-07` empty-bus sweep & 4-antenna unit health cards, inline 1-click alert triage, persistent `62% / 38%` Master-Detail split workspaces with sticky tabbed right-hand Inspector drawers, Adaptive Live Canvas auto-docking the Fleet Map when `features.live_location` is on, and mobile Hero Ride Card + 3-stat strip + vertical Journey Stepper) backed exclusively by honest Rev R/AIS-140 telemetry (dropping fake demo `Fuel L`, `CO₂ kg`, `Finance ₹`, tap photos, and SOS). Powered by single-tx `db.InTenantReadOnly` aggregate endpoints (`≤ 4` SQL statements on `GET /api/school/dashboard`, `≤ 3` on `GET /api/{parent,student}/home`, `p95 < 50 ms`, 30 s foreground-only query refresh) and rendered with internal `<svg>` / Jetpack Compose `Canvas` / SwiftUI `Shape` / Flexbox primitives — **zero new npm, Go, Maven, or SPM charting/animation dependencies** (Invariants 9 & 10; 08 M8R.34–M8R.36) | Delivers the interactive executive clarity customers expect from the showcased prototype while staying 100% honest to Rev R hardware, `< 50 ms` single-node budgets, and zero supply-chain bloat | Static text-only KPI pages; shipping fabricated fuel/CO₂/fee numbers; adding `recharts`/`d3`/`victory-native` or WebSocket connection storms |

Approved Go modules beyond Cargo's: `mochi-mqtt/server/v2` (A8), `santhosh-tekuri/jsonschema/v6` (protocol validation,
from Previa Fleet), `golang.org/x/oauth2` (FCM service-account token — not used: M4.4 signs the JWT with the standard library, human decision 2026-12-16), `go-webauthn/webauthn` v0.18 (A24 admin
passkeys; Cargo turned out to have none, M1.4a). Firmware libraries: ArduinoJson, TinyGSM,
MFRC522 (or Adafruit PN532), U8g2, esp32-camera (Rev B; Rev R needs no camera or 13.56 MHz library — its R300 UHF driver is our own UART code, A33). App: see `.agents/approved-deps.txt`.
Portal: `qrcode-generator` (MIT, no dependencies) for the printable school QR at `/guardians/qr` (M2.3c), in a lazy
chunk; it encodes `https://sumarg.previasoftwares.com/i/<school code>`, the same link as the invite SMS.
App: `@react-native-firebase/app` + `/messaging` 26.4.2 (Apache-2.0) only for the iOS FCM token (M5.3; FCM refuses
the APNs token `expo-notifications` gives, and FCM HTTP v1 stays the one sender path, A10 — decision 2026-12-16).
Pinned to 26 (CocoaPods, `disableSPM`) with `expo-build-properties` `ios.useFrameworks: "static"`: v27 needs
Firebase's SPM-only Apple SDK 13 with dynamic frameworks and is tested on Expo 58, not our 54 (human decision
2026-12-17); move to v27 with the Expo upgrade. Messaging is linked on iOS only (`mobile/react-native.config.js`):
Android keeps expo-notifications' own token and messaging service. Display, channels and taps stay in
expo-notifications.
App: `react-native-screens` ~4.16.0 and `react-native-safe-area-context` ~5.6.0 (both MIT, no install scripts) are
expo-router's companion libraries, listed directly so they stay on Expo SDK 54's versions (M11.3, 2026-12-19). As
bare peer dependencies, npm had installed screens 4.30, whose code fails React Native 0.81's codegen when
bundling, and `expo install --check` does not see them. Move them with the Expo upgrade (`npx expo install --fix`).
App: `@expo/vector-icons` ^15 (MIT, Expo's own, already installed as a dependency of `expo`) draws the tab bar
icons from its bundled Ionicons font (M11.4, 2026-12-19); listed directly because the app imports it.
App tests (dev only, not in the bundle): `@testing-library/react-native` 13.3.3 (MIT, Callstack, no install scripts)
renders screens in jest for the M8R.11 feature-switch tests, with its peer `react-test-renderer` pinned 19.1.0 (= React
19.1, the version jest-expo already ships). 14.x needs a further `test-renderer` package; npm otherwise picks the latest
`react-test-renderer`, which needs a newer React. Move both with the Expo/React upgrade (2026-12-20).
App: `expo-task-manager` ~14.0.9 (MIT, Expo core module, zero install scripts; human decision 2026-12-26, M8R.30 / V39)
runs the crew-only background location task (`TaskManager.defineTask` + `expo-location` `startLocationUpdatesAsync`)
while a bus trip is running with the phone locked, solely for the M8R.29 campus-return trip-end check (A38). Move with
the Expo upgrade (`npx expo install --fix`).

## 3. Request flows

**Portal / app request:** parse token `<tenant_id>.<token>` → `db.InTenant(Read/Write)` → `GetSession` under RLS →
role/campus scope → handler → commit *(Cargo)*. Parent endpoints additionally check that every student/route/trip id
in the request belongs to one of the guardian's children (`student_guardians`) — out of scope → 404.

**Unit connect:** TCP accept (connects per address per minute, open-connection cap, 10 s for TLS + CONNECT) →
MQTT 3.1.1 CONNECT (client id = username = uid, password = 32-char secret, keep-alive 10–900 s, Last Will only on
its own `status`) → backoff per uid + address after 5 failures → ingest looks up `bus_units` (platform pool); unknown,
`stock`, `repair` and `retired` are refused **before** argon2 and counted → argon2id verify (2 at a time) → ACL:
publish only `v1/t/{tk}/d/{uid}/{telemetry,status,ack,photo/<seq>}`, subscribe only `…/{config,cmd}`, no wildcards;
nothing a unit sends is retained by the broker, status and Last Will included (`{tk}` is free-form, and the server takes
status from the pipeline); ≤ 64 KB per packet, per-unit publish limit → tenant and bus taken from the DB row, never
from the topic's `{tk}`. The pipeline (`ingest.Sink`) runs before the PUBACK, so an unstored message stays in the
unit's journal (`internal/ingest`, M3.1).

**Tap → push:** see §1. One transaction: boarding + notifications + alert (unknown card) + audit. Stop
arrivals/departures (`trip_stops`) come from the fixes, in the positions' transaction (M4.2b, docs/05 §5). Pushes go out within ~2 s of the publish when the bus has signal; with no signal the journal replays later
and the notification is marked late (older than 10 min → "Aarav boarded at 7:42 (delayed update)").

## 4. Budgets

| Item | Target |
|---|---|
| Tap → parent push (bus online) | < 5 s p95 |
| Position → parent map | ≤ 15 s (10 s reporting + 10 s polling, worst case) |
| API reads | p95 < 50 ms; ≤ 5 statements; live endpoints served from memory |
| Unit data | ≤ 250 MB/month incl. photos (docs/13 §8) |
| RAM caps (this product) | db 1 GB · api 192 MB · worker 192 MB · ingest 256 MB ≈ **1.65 GB** |
| Connections | api 8 + 3, worker 3, ingest 4 → 18 < `max_connections=30` |

## 5. Layout

```
previa-school-fleet/
├── backend/        Go: cmd/{schoolfleet,migrate} · platform/ (shared with Cargo + protocol, devicesecret, argon2id
│                   from Previa Fleet) · internal/{api,tenant,parent,driver,admin,ingest,worker,shared,store}
│                   · queries/{tenant,platform} · migrations/
├── frontend/       school portal + /admin (React)
├── mobile/         Expo app (parent + driver)
├── firmware/       PlatformIO project for the SB unit
├── tools/simulator Go virtual buses over MQTT (M3, ported from Previa Fleet)
├── infra/ · docs/ · reference/demo/ · .agents/
```
Conventions for Go, SQL, portal and infra are the same as Previa Cargo (`.agents/rules/`); firmware and mobile have
their own rules files.
