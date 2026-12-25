---
name: next
description: "Single-prompt autopilot (/next): inspects current project state and executes the next unblocked step—building code with Neon+Helium subagents or routing directly to the next required gate in IDE or CLI."
---
# Single-Prompt Project Autopilot (`/next`)

Works with **zero arguments** (`/next`) or an explicit task ID (`/next M8R.6`).

1. **Detect Exact Lifecycle Stage**:
   - Read `.agents/handoff/STATE.json`, `[OPEN]` tickets in `.agents/handoff/MAILBOX.md`, and `bash .agents/scripts/docsec.sh docs/08-plan.md "M8R"`.
   - Never select parked `[-]` or completed `[x]` rows. If an explicit ID is `[-]`, state what it waits for and stop.
   - If uncommitted work is already built and waiting on Carbon gates, do **not** start a second task—route immediately to `/break`, `/hack`, `/verify`, `/customer`, or `/ship`!
2. **Surface & Gate Check**:
   - If the next task has unresolved product/ADR ambiguities (`docs/09`), tell Shubham in 2 lines and point to `/decide` (`make agy-decide` on Carbon).
   - Tagged **`[hw]`** → confirm the physical Rev R rig/board is connected first.
   - If typed in IDE for a heavy backend/SQL/firmware/simulator build (or typed in CLI for a visual UI/browser task), note the surface trade-off briefly and proceed with the permitted portion (or write an `[OPEN]` ticket via `/handoff-surface` when live `/browser` or local DB/Docker execution is needed).
3. **Execute Multi-Agent Build (`mgr-eng-lead` coordinating `Neon` + `Helium`)**:
   - Spawn `jr-repo-scout` (`Helium`) to map files, SQL queries, handlers, and doc sections.
   - Restate acceptance criteria in 2–3 lines.
   - Dispatch `sr-backend-go`, `sr-client-ux`, or `sr-firmware-hw` (`Neon`) in parallel with `jr-test-sim` (two-school tests & `rev-r-*` simulator scenarios) and `jr-ui-i18n` (`en`/`gu`/`hi`, `make sqlc`, `make gen-api`) (`Helium`).
   - Run local unit/lint checks (`make lint test` / `npm test` / `make fw-test`).
4. **Auto-Handoff & Next Single Command**:
   - Let the `Stop` hook update `.agents/handoff/STATE.json` and `HANDOFF.md`.
   - Conclude with `### Next Step`, pointing to the exact next single command (`/break`, `/hack`, `/verify`, or `/customer`) and whether to run it in **Antigravity IDE** or **`agy` CLI**.
