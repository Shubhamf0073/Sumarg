# Sumarg — Live Cross-Surface Engineering Handoff

> Auto-maintained by `.agents/hooks/stop_verify_and_handoff.py` and `/handoff-surface`. Shared by **Antigravity IDE**, **Android Studio (ACP)**, and **`agy` CLI**.

## Current Snapshot
- **Milestone**: `M12` (Release 1.0 KSV Modules, Portal Completions & Staging Zero-2FA)
- **Last Completed Task**: `M12.1` — *Full School Settings (`FR-013`, `docs/16 §8`)*
- **Active Task**: `M12.2` — *One-Day Substitute Driver / Bus (`FR-089`), Void Wrong Boarding (`FR-048`) & Incident Photo Viewer (`FR-065`)* (`[opus] [deslop] [review]`)
- **Next Candidate Task**: `M12.3` — *Excel (`.xlsx`) & PDF Report Exports (`FR-068`)* (`[deslop] [review]`)
- **Hold Mode**: `false` (Active Antigravity multi-agent workflow enabled)
- **Active Writer Lock**: `none`

## Carbon Adversarial, Verification & Customer Gates (for `M12.2`)
- **Resilience & Traffic Challenger (`chaos-breaker` on Carbon)**: `PENDING`
- **Adversarial AppSec Auditor (`security-hacker` on Carbon)**: `PENDING`
- **Code & Integration (`qa-verifier` on Carbon)**: `PENDING`
- **Security, RLS & Protocol (`sec-auditor` on Carbon)**: `PENDING`
- **Indian Customer Council (`customer-india` on Carbon)**: `PENDING`

## Active Decisions & Constraints to Preserve
- **UI/UX Baseline**: Hallway and Midnight modes (`f61382b`) are live across `frontend/` and `mobile/`. Preserve server-driven feature switches (`M8R.11`/`M8R.11a`: `sos`, `live_location`, `boarding_photos` off by default), 3-role app (`(parent)`, `(driver)`, `(staff)`), and `en`/`gu`/`hi` localization.
- **Rev R Domain Separation (`DR-01..DR-08`)**: Keep parent-declared absence, automatic `not_on_bus` (`M8R.14`), explicit missing-rider reports, and empty-bus `left_on_bus` (`M8R.13`) strictly distinct. A UHF tag read or silence never proves physical child location by itself.
- **Confirmed `M8R.14` (`V22`) Ruling (2026-12-25)**: Store per-student rows in forced-RLS `trip_not_boarded` (never `absences`), raise one `high` `not_on_bus` alert per trip (`not_on_bus:<trip>`, staff push + portal bell, no parent/crew push), judge `to_school` on same-day trip end with scan/boarding evidence (skipping next-day `00:30` sweeps and silent units) and `from_school` at `>= 3` `camp`/`dep` scans (or `dep` + moving scan / trip end), match same-day + same-direction `boardings` / `trip_scan_lists` / same-window `no_trip` reads across all school buses, and clear `trip_not_boarded` + auto-resolve the alert when all listed students clear under advisory lock space `4` (`locks.TenantNotOnBus`).
- **Confirmed `M8R.26` (`V37`) Ruling (2026-12-26)**: Auto-start scheduled trips (`started_by = 'auto'`, `started_at = GREATEST(planned_start, first_read_at)`) under `locks.BusTrips` once `planned_start` has arrived (up to `+2 h`, no newer trip window active) and the bus reads an active school `rfid_cards` UID via Rev R `DOOR` or non-`empty` `SCAN` in `[planned_start - 30m, planned_start + 2h]` (inline in `StoreEvents` + every 10 s in `TripFollowUp`); auto-end any older still-running trip on that bus (`ended_by = 'auto'`), ungated on `inspection_failed`; queue `TRIP_START` + `trip_started` pushes; extend `TripFollowUp.recheck` to re-decide pre-start `no_trip` `TAP`, `DOOR`, and moving `SCAN` oldest-first (`camp`/`dep` remain list-only via `AttachCampusScans`) so `left_on_bus` reaches crew.
- **Confirmed `M8R.30` (`A38`, `V39`) Ruling (2026-12-26)**: Store crew phone GPS fixes in forced-RLS `trip_crew_positions` (`00040`, `sf_app` append-only `SELECT, INSERT`, purged via `PurgeTripCrewPositions` on `position_retention_days`, never touching `positions`/`vehicle_live`); `POST /api/crew/trips/{id}/positions` accepts 1..20 fixes for the running trip's assigned `driver` or `attendant` (`404` foreign/unassigned, `409 trip_not_started`, `12/min` per-crew rate limit); `expo-task-manager` `~14.0.9` drives `sumarg-crew-trip-location` (`30 s` / `20 m`) after crew-only `en`/`gu`/`hi` Prominent Disclosure, tearing down on trip end/`401`/`403`/`404`/`409`/`423`/sign-out.
- **Confirmed `M8R.29` (`V37`) Ruling (2026-12-26)**: Auto-end running trips (`ended_by = 'auto'`, `ended_at = GREATEST(started_at, scan_at, fix_at)`) under `trips FOR UPDATE SKIP LOCKED → locks.BusTrips` once an unbroken known 0-card Rev R `SCAN` (`why IN ('stop','empty')`, `scan_cards = '{}'`, after settling `PendingDoors` and linking `trip_id` on an ending `empty` scan) pairs with an unbroken in-campus `trip_crew_positions` fix from the assigned driver or attendant (`<= geofence_m`, no newer out-of-geofence fix, `scan_at <= fix_at + 10m`), guarded against yard-start false ends (`from_school`: prior crew fix outside `geofence_m + 100m`; `to_school`: `>= 1` non-voided boarding or prior crew fix outside `geofence_m + 100m`; scans >10m before campus entry also require zero riders whose latest boarding is `board`); evaluated post-commit in `StoreEvents` and in `TripFollowUp` (woken via geofence-gated `NOTIFY sf_trips` on `POST /api/crew/trips/{id}/positions`), passing `fix.(lat, lon)` to `QueueArrivedSchoolPlatform` and queuing unit `TRIP_END`; `00:30 IST` sweep unchanged.
- **Driver Phone Constraint**: Some buses operate without an active driver smartphone/session; trip lifecycle (`M8R.16`, `M8R.26`, `M8R.29`) and `M8R.14` campus-end judgment must degrade safely when no crew session exists.
- **Confirmed `A39`–`A41` (`V1`, `L3`, `V40`) Rulings (2026-12-27)**:
  - **Brand & Store (`A39`, `[-] M8R.31`)**: Product name stays **Sumarg** (`Sumarg: Campus & Bus Safety`, `27/30` chars, gated on `L3` IP India Classes 9 & 42 check before `G-BRAND-LOCK`); brand icon split into Tier 1 `1024×1024` Master Tactile Hero Icon + Tier 2 `< 2 KB` 1-color `docs/brand/logomark.svg` (parked in `[-] M8R.31` pending Founder + COO visual benchmark sign-off).
  - **Schools + Universities & 4th Role `student` (`A40`, `M8R.32`–`M8R.33`, `M8R.36`)**: Freeze `/api/school/*` wire paths & SQL enums; add `tenants.institution_kind IN ('school','university','trust')` + higher-ed `board` values + 6-token post-login `en`/`gu`/`hi` dictionary; add 4th mobile role `student` (`client = 'student_app'`, `/api/student/*`, self-only `404` scope, 3-gate `student_login_enabled` + `students.app_access` + partial-unique 10-digit `students.mobile`, role-scoped `otp_challenges.scope`, anti-screenshot live-clock Digital Campus Bus Pass, policy-gated `student_self_absence` co-notifying linked guardians).
  - **Interactive Command-Center Dashboards (`A41`, `M8R.34`–`M8R.36`)**: Single-tx `db.InTenantReadOnly` aggregate endpoints (`≤ 4` SQL queries on `/api/school/dashboard`, `≤ 3` on `/api/{parent,student}/home`, `p95 < 50 ms`, `30 s` foreground refresh) driving honest Rev R SVG/Canvas/Shape rings, IST activity bars, `DR-07` empty-bus sweep & 4-antenna unit health, inline alert triage, and persistent `62%/38%` Master-Detail split inspector drawers with zero new third-party dependencies.

## Live Session Status (Auto-Updated on Turn Stop)
<!-- AUTO-STATUS-START -->
- **Last Touch**: `2026-12-25T22:45:30Z` | Surface: `ide` | Agent: `mgr-eng-lead` | Model: `gemini-4-carbon`
- **Modified App Files**: none (`M8R.30` shipped in `a757c20`)
- **Stop Hook Verification**: `CLEAN` | Open Cross-Surface Mailbox Tickets: `0`
<!-- AUTO-STATUS-END -->
