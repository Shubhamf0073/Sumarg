---
name: chaos-break
description: "Run chaos-breaker (Gemini Carbon) to audit code resilience against 7:15 AM 30-bus traffic surges, DB lock/pool contention, network drops, flash journal replays, and Rev R hardware/domain edge cases."
---
# Defensive Resilience, Traffic & Edge-Case Challenge (`/chaos-break`)

Requires **Gemini Carbon (`gemini-4-carbon`, High effort)** running as `chaos-breaker` (read-only defensive analysis + local repository unit/race tests only).

1. **Inspect Scope**: Read `git diff` (or the target subsystem) and trace concurrency, database connections, locks, queues, and failure recovery.
2. **Stress & Edge-Case Matrix**:
   - **Morning School-Bell Surge**: 30+ buses × 50 UHF cards + concurrent parent opens + FCM worker leases (`DB_MAX_CONNS`, Argon2 2-slot semaphore, Mochi `MaximumClients`, `LISTEN` channels, N+1 queries).
   - **Locking & Time Boundaries**: Out-of-order student advisory locks (`A,B` vs `B,A`), concurrent empty-bus `IGN_OFF` scans (`M8R.13a`), `version` `409` races, `00:00 UTC` partition boundary, `00:30 IST` stale-trip auto-end vs late journal replay.
   - **Rev R Field Realities**: 12/24 V bus cranking brownouts, 4G blackouts + 7-day journal burst (>300 publishes/min `PUBACK` backpressure), unknown `pv` scan baseline after reboot (`M8R.4a`), ghost vs missed door reads, buses with **no driver smartphone session**, and co-guardian cutoff races (`06:00`/`12:00 IST`).
   - **Local Race Verification**: Run `go test -race` on touched Go packages and `make fw-test` on touched C++ logic (never generate DoS scripts or hit staging/production URLs).
3. **Output**: Prioritized `SEV-0` / `SEV-1` / `SEV-2` failure report citing `path:line`, exact failure timeline, and concrete defensive fixes for `@sr-backend-go`, `@sr-client-ux`, or `@sr-firmware-hw`. End with `### Next Step`.
