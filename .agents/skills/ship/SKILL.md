---
name: ship
description: "Single-prompt task closeout (/ship): confirms required Carbon gates passed, ticks [x] in docs/08-plan.md, advances STATE.json to the next task, commits cleanly, and suggests the next IDE or CLI command."
---
# Single-Prompt Task Closeout (`/ship`)

Best run in **`agy` CLI** (`make agy-ship`). Works with zero arguments.

1. **Gate Check**: Inspect `.agents/handoff/STATE.json` and recent turn verdicts:
   - Require `/verify` (`sec_auditor` + `qa_verifier`) green for `[review]` / `[opus]` / `[carbon]` tasks.
   - Require `/break` + `/hack` reviewed on backend, SQL, auth, or MQTT protocol changes.
   - Require `/customer` reviewed on user-facing portal, mobile, push-notification, or onboarding changes.
   - If a required gate hasn't run yet, stop and output that exact single command in `### Next Step`.
2. **Plan & Handoff Update**:
   - Tick `- [x]` on the completed task row in `docs/08-plan.md` (recording a concise 1–2 line completion note matching `docs/08` style; never alter historical IDs or parked `[-]` rows).
   - Advance `.agents/handoff/STATE.json` `active_task` to the next open `- [ ]` row in the current milestone, reset `gates` to `PENDING`, and mark fulfilled `[OPEN]` tickets in `MAILBOX.md` as `[DONE]`.
3. **Commit & Next Task Routing**:
   - Stage task files (`git status` sanity check—zero secrets or stray artifacts) and commit `<task id>: <what changed>`. Always ask Shubham before `git push`.
   - Inspect the newly queued `- [ ]` task and output `### Next Step`, explicitly recommending **Antigravity IDE** or **`agy` CLI** and the single next command (`/decide` or `/next`).
