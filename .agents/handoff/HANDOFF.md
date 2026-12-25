# Sumarg — Live Cross-Surface Engineering Handoff

> Auto-maintained by `.agents/hooks/stop_verify_and_handoff.py` and `/handoff-surface`. Shared by **Antigravity IDE** and **`agy` CLI**.

## Current Snapshot
- **Milestone**: `M8R` (Rev R tapless UHF boarding unit, vendor GPS, no SOS)
- **Base Commit**: `f61382b` (`UI-REDESIGN-01: redesign portal and mobile with Hallway and Midnight modes`)
- **Next Candidate Task**: `M8R.14` — *Not on the bus* (`[carbon] [review]`, `docs/09 V22`)
- **Hold Mode**: `false` (Active Antigravity multi-agent workflow enabled)
- **Active Writer Lock**: `none`

## Carbon Adversarial, Verification & Customer Gates
- **Resilience & Traffic Challenger (`chaos-breaker` on Carbon)**: `PENDING` (run `/chaos-break` on `f61382b` or after `M8R.14` build)
- **Adversarial AppSec Auditor (`security-hacker` on Carbon)**: `PENDING` (run `/security-hack` on `f61382b` or after `M8R.14` build)
- **Code & Integration (`qa-verifier` on Carbon)**: `PENDING` (for `M8R.14`)
- **Security, RLS & Protocol (`sec-auditor` on Carbon)**: `PENDING` (for `M8R.14`)
- **Indian Customer Council (`customer-india` on Carbon)**: Ready for post-redesign UAT on `f61382b` or next customer-facing delta

## Active Decisions & Constraints to Preserve
- **UI/UX Baseline**: Hallway and Midnight modes (`f61382b`) are live across `frontend/` and `mobile/`. Preserve server-driven feature switches (`M8R.11`/`M8R.11a`: `sos`, `live_location`, `boarding_photos` off by default), 3-role app (`(parent)`, `(driver)`, `(staff)`), and `en`/`gu`/`hi` localization.
- **Rev R Domain Separation (`DR-01..DR-08`)**: Keep parent-declared absence, automatic `not_on_bus` (`M8R.14`), explicit missing-rider reports, and empty-bus `left_on_bus` (`M8R.13`) strictly distinct. A UHF tag read or silence never proves physical child location by itself.
- **Driver Phone Constraint**: Some buses operate without an active driver smartphone/session; trip lifecycle (`M8R.16`, `M8R.26`, `M8R.29`) and `M8R.14` campus-end judgment must degrade safely when no crew session exists.

## Live Session Status (Auto-Updated on Turn Stop)
<!-- AUTO-STATUS-START -->
- **Last Touch**: `2026-12-25T10:35:25Z` | Surface: `ide` | Agent: `mgr-eng-lead` | Model: `gemini-4-carbon`
- **Modified App Files**: .gitignore, README.md, AGENTS.md, tools/agy/run.sh
- **Stop Hook Verification**: `CLEAN` | Open Cross-Surface Mailbox Tickets: `1`
<!-- AUTO-STATUS-END -->
