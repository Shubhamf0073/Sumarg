# Cross-Surface Mailbox (`agy CLI` ↔ `Antigravity IDE`)

Append concise baton-pass tickets here via `/handoff-surface` whenever work shifts between **`agy` CLI** (backend/SQL/firmware/simulator/headless audits) and **Antigravity IDE** (UI/UX, `/browser` visual testing, interactive diffs, customer walkthroughs). Mark handled tickets `[DONE]` so `session_sync.py` only injects `[OPEN]` items at `SessionStart`.

## Tickets

### [OPEN] 2026-12-25 — Initial Antigravity IDE ↔ CLI Bridge Ready
- **FROM**: `setup`
- **FOR**: `IDE` (`@customer-india`) or `CLI` (`@mgr-eng-lead` / `@exec-cpo`)
- **CONTEXT**: `.claude/` has been retired and replaced by the unified Antigravity `.agents/` org hierarchy, hooks, skills, and auto-handoff bus.
- **ACTION (`IDE`)**: Select **Gemini Carbon (High)** and run `/customer-verify` on `frontend/` + `mobile/` (`f61382b` Hallway & Midnight redesign) using the built-in `browser` subagent.
- **ACTION (`CLI`)**: Run `./tools/agy/run.sh carbon exec-cpo "/org-decision Scope M8R.14 edge cases (V22)"` or `./tools/agy/run.sh lead "/work-task M8R.14"`.
