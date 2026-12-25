---
name: status
description: "Single-prompt project dashboard: shows current milestone, active task, Carbon verification gates, open IDE<->CLI mailbox tickets, and the exact next single command to run in IDE or CLI."
---
# Project & Cross-Surface Dashboard (`/status`)

Requires zero arguments. Give Shubham an instant, high-signal 10-line overview:

1. Read `.agents/handoff/STATE.json`, `.agents/handoff/MAILBOX.md`, and the active milestone section in `docs/08-plan.md` (`bash .agents/scripts/docsec.sh docs/08-plan.md "M8R"`).
2. Check working tree cleanliness (`git status -sb`).
3. Output a compact dashboard:
   - **Milestone & Active Task**: current milestone, first open `- [ ]` task ID + tags (`[opus]`/`[carbon]`, `[review]`, `[hw]`), and count of `[x]` done / `[ ]` open / `[-]` parked tasks in `M8R`.
   - **Gate Status (`STATE.json`)**: `chaos_breaker`, `security_hacker`, `sec_auditor`, `qa_verifier`, `customer_india`.
   - **Open IDE ↔ CLI Mailbox Tickets**: any `[OPEN]` baton passes in `MAILBOX.md`.
   - **Top Parked Blockers (`[-]`)**: external items waiting on tracker vendor, PCB supplier, bench rig, or registrations.
4. End with `### Next Step` naming whether **Antigravity IDE** or **`agy` CLI** is best right now and the single command (`/decide`, `/next`, `/break`, `/hack`, `/verify`, `/customer`, or `/ship` / `make agy-<cmd>`).
