# Cross-Surface Mailbox (`agy CLI` ↔ `Antigravity IDE`)

Append concise baton-pass tickets here via `/handoff-surface` whenever work shifts between **`agy` CLI** (backend/SQL/firmware/simulator/headless audits) and **Antigravity IDE** (UI/UX, `/browser` visual testing, interactive diffs, customer walkthroughs). Mark handled tickets `[DONE]` so `session_sync.py` only injects `[OPEN]` items at `SessionStart`.

## Tickets

### [DONE] 2026-12-25 — Initial Antigravity IDE ↔ CLI Bridge Ready
- **FROM**: `setup`
- **FOR**: `IDE` (`@customer-india`) or `CLI` (`@mgr-eng-lead` / `@exec-cpo`)
- **CONTEXT**: `.claude/` has been retired and replaced by the unified Antigravity `.agents/` org hierarchy, hooks, skills, and auto-handoff bus. `M8R.14` completed all Carbon gates (`/decide`, `/break`, `/hack`, `/verify`, `/customer`) and shipped on `2026-12-26`.
- **NEXT**: Run `make agy-decide` (`/decide`) on `M8R.26` (`docs/09 V37`) in CLI, or run live `/browser` visual check in Antigravity IDE anytime.
