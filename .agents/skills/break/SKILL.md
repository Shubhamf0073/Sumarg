---
name: break
description: "Single-prompt Carbon resilience & traffic challenger (/break): runs chaos-breaker on the current diff or active task across 7:15 AM 30-bus surges, DB locks/races, journal floods, and Rev R faults."
---
# Single-Prompt Carbon Resilience & Traffic Challenger (`/break`)

Requires **Gemini Carbon (`gemini-4-carbon`, High effort)** as `chaos-breaker`. Works with zero arguments (`/break` auto-targets uncommitted `git diff`, or `HEAD` commit if clean) or `/break <subsystem>`.

1. **Defensive Stress & Concurrency Audit**:
   - Trace peak 7:15 AM school-bell load (30+ buses × 50 UHF tags + parent app refresh storm + FCM worker leases) against `DB_MAX_CONNS`, Argon2 2-slot semaphore, Mochi `MaximumClients`, `LISTEN` channels, and query indexes.
   - Check lock ordering (`locks.StudentBoardings` `A,B` vs `B,A`, per-bus `left_on_bus` lock), `00:00 UTC` partition boundaries, `00:30 IST` stale-trip auto-end vs late journal replays, unknown `pv` scan baselines after reboot (`M8R.4a`), 12/24 V power drops, and buses with **no driver smartphone session**.
   - Run local `go test -race` on touched Go packages and `make fw-test` on touched C++ logic (strictly local unit/race tests—never DoS scripts or live hosts).
2. **Output**: `SEV-0` / `SEV-1` / `SEV-2` failure scenarios with `path:line` and concrete defensive fixes, plus `### Next Step` (`/next` to patch findings, or `/hack` / `make agy-hack` if clean).
