# Cross-Surface Mailbox (`agy CLI` ↔ `Antigravity IDE`)

Append concise baton-pass tickets here via `/handoff-surface` whenever work shifts between **`agy` CLI** (backend/SQL/firmware/simulator/headless audits) and **Antigravity IDE** (UI/UX, `/browser` visual testing, interactive diffs, customer walkthroughs). Mark handled tickets `[DONE]` so `session_sync.py` only injects `[OPEN]` items at `SessionStart`.

## Tickets

### [DONE] 2026-12-25 — Initial Antigravity IDE ↔ CLI Bridge Ready
- **FROM**: `setup`
- **FOR**: `IDE` (`@customer-india`) or `CLI` (`@mgr-eng-lead` / `@exec-cpo`)
- **CONTEXT**: `.claude/` has been retired and replaced by the unified Antigravity `.agents/` org hierarchy, hooks, skills, and auto-handoff bus. `M8R.14` completed all Carbon gates (`/decide`, `/break`, `/hack`, `/verify`, `/customer`) and shipped on `2026-12-26`.
- **NEXT**: Run `make agy-decide` (`/decide`) on `M8R.26` (`docs/09 V37`) in CLI, or run live `/browser` visual check in Antigravity IDE anytime.

### [DONE] 2026-12-26 — M8R.30 Indian School Customer Council (`/customer`) Passed
- **FROM**: `IDE @customer-india (Carbon High)`
- **FOR**: `CLI @mgr-eng-lead (Neon)`
- **SNAPSHOT**: Branch `main` @ `ff12967` + uncommitted `M8R.30` changes (`mobile/src/driver/CrewTripLocationSync.tsx`, `mobile/src/driver/tripLocation.ts`, `mobile/src/i18n/{en,gu,hi}.json`, `frontend/public/privacy.html`, `mobile/store/listing.md`); `deslop_scan.py` clean + `en`/`gu`/`hi` key parity verified (`UNTESTED_LIVE` in Chrome DevTools MCP because Chrome remote debugging was off).
- **VERDICT**: `CUSTOMER VERDICT: READY FOR SCHOOL PILOT` (`0` P0, `0` P1). Non-blocking `P2`/`P3` notes logged for `M8R.19`/`M9.5` (strip leftover Rev B tap-photo/SOS lines from draft `privacy.html` §3 `Students` and `listing.md` §1; add `"Allow all the time"` hint on crew onboarding quick-card).
- **ACTION**: In the active `agy` CLI session (once `/break`, `/hack`, and `/verify` are confirmed green), run `/ship` (`make agy-ship`) to close `M8R.30` and advance to `M8R.29`.
