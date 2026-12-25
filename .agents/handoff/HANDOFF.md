# Sumarg — Live Cross-Surface Engineering Handoff

> Auto-maintained by `.agents/hooks/stop_verify_and_handoff.py` and `/handoff-surface`. Shared by **Antigravity IDE** and **`agy` CLI**.

## Current Snapshot
- **Milestone**: `M8R` (Rev R tapless UHF boarding unit, vendor GPS, no SOS)
- **Last Completed Task**: `M8R.26` — *Automatic trip start* (`ff12967`)
- **Active Task**: `M8R.30` — *Driver's phone position during a running trip* (`[opus] [review]`, `00040_trip_crew_positions.sql`, `POST /api/crew/trips/{id}/positions`, `CrewTripLocationSync` + `expo-task-manager`, `privacy.html` v0.2, `mobile/store/listing.md`)
- **Next Candidate Task**: `M8R.29` — *Automatic trip end* (`[opus] [review]`, `docs/09 V37`)
- **Hold Mode**: `false` (Active Antigravity multi-agent workflow enabled)
- **Active Writer Lock**: `cli`

## Carbon Adversarial, Verification & Customer Gates (for `M8R.30`)
- **Resilience & Traffic Challenger (`chaos-breaker` on Carbon)**: `PATCHED_REVERIFY` (confirm in CLI before `/ship`)
- **Adversarial AppSec Auditor (`security-hacker` on Carbon)**: `PENDING` in `STATE.json` (confirm CLI `/hack` verdict before `/ship`)
- **Code & Integration (`qa-verifier` on Carbon)**: `PENDING` in `STATE.json` (confirm CLI `/verify` verdict before `/ship`)
- **Security, RLS & Protocol (`sec-auditor` on Carbon)**: `PENDING` in `STATE.json` (confirm CLI `/verify` verdict before `/ship`)
- **Indian Customer Council (`customer-india` on Carbon)**: `REVIEWED_2026-12-25T22:28:00Z` — **`READY FOR SCHOOL PILOT`** (`0` P0, `0` P1; `P2`/`P3` pre-`M9.5` draft policy & driver onboarding notes recorded)

## Active Decisions & Constraints to Preserve
- **UI/UX Baseline**: Hallway and Midnight modes (`f61382b`) are live across `frontend/` and `mobile/`. Preserve server-driven feature switches (`M8R.11`/`M8R.11a`: `sos`, `live_location`, `boarding_photos` off by default), 3-role app (`(parent)`, `(driver)`, `(staff)`), and `en`/`gu`/`hi` localization.
- **Rev R Domain Separation (`DR-01..DR-08`)**: Keep parent-declared absence, automatic `not_on_bus` (`M8R.14`), explicit missing-rider reports, and empty-bus `left_on_bus` (`M8R.13`) strictly distinct. A UHF tag read or silence never proves physical child location by itself.
- **Confirmed `M8R.14` (`V22`) Ruling (2026-12-25)**: Store per-student rows in forced-RLS `trip_not_boarded` (never `absences`), raise one `high` `not_on_bus` alert per trip (`not_on_bus:<trip>`, staff push + portal bell, no parent/crew push), judge `to_school` on same-day trip end with scan/boarding evidence (skipping next-day `00:30` sweeps and silent units) and `from_school` at `>= 3` `camp`/`dep` scans (or `dep` + moving scan / trip end), match same-day + same-direction `boardings` / `trip_scan_lists` / same-window `no_trip` reads across all school buses, and clear `trip_not_boarded` + auto-resolve the alert when all listed students clear under advisory lock space `4` (`locks.TenantNotOnBus`).
- **Confirmed `M8R.26` (`V37`) Ruling (2026-12-26)**: Auto-start scheduled trips (`started_by = 'auto'`, `started_at = GREATEST(planned_start, first_read_at)`) under `locks.BusTrips` once `planned_start` has arrived (up to `+2 h`, no newer trip window active) and the bus reads an active school `rfid_cards` UID via Rev R `DOOR` or non-`empty` `SCAN` in `[planned_start - 30m, planned_start + 2h]` (inline in `StoreEvents` + every 10 s in `TripFollowUp`); auto-end any older still-running trip on that bus (`ended_by = 'auto'`), ungated on `inspection_failed`; queue `TRIP_START` + `trip_started` pushes; extend `TripFollowUp.recheck` to re-decide pre-start `no_trip` `TAP`, `DOOR`, and moving `SCAN` oldest-first (`camp`/`dep` remain list-only via `AttachCampusScans`) so `left_on_bus` reaches crew.
- **Confirmed `M8R.30` (`A38`, `V39`) Ruling (2026-12-26)**: Store crew phone GPS fixes in forced-RLS `trip_crew_positions` (`00040`, `sf_app` append-only `SELECT, INSERT`, purged via `PurgeTripCrewPositions` on `position_retention_days`, never touching `positions`/`vehicle_live`); `POST /api/crew/trips/{id}/positions` accepts 1..20 fixes for the running trip's assigned `driver` or `attendant` (`404` foreign/unassigned, `409 trip_not_started`, `12/min` per-crew rate limit); `expo-task-manager` `~14.0.9` drives `sumarg-crew-trip-location` (`30 s` / `20 m`) after crew-only `en`/`gu`/`hi` Prominent Disclosure, tearing down on trip end/`401`/`403`/`404`/`409`/`423`/sign-out.
- **Driver Phone Constraint**: Some buses operate without an active driver smartphone/session; trip lifecycle (`M8R.16`, `M8R.26`, `M8R.29`) and `M8R.14` campus-end judgment must degrade safely when no crew session exists.

## Live Session Status (Auto-Updated on Turn Stop)
<!-- AUTO-STATUS-START -->
- **Last Touch**: `2026-12-25T22:28:00Z` | Surface: `ide` | Agent: `customer-india` | Model: `gemini-4-carbon`
- **Modified App Files**: `M8R.30` uncommitted worktree (`backend/`, `mobile/`, `frontend/public/privacy.html`, `docs/`)
- **Stop Hook Verification**: `CLEAN` | Open Cross-Surface Mailbox Tickets: `1`
<!-- AUTO-STATUS-END -->
