---
name: handoff-surface
description: "Synchronize work between agy CLI and Antigravity IDE—updating .agents/handoff/MAILBOX.md, STATE.json, and HANDOFF.md, transferring writer locks, and outputting the exact prompt for the other surface."
---
# Cross-Surface Baton Pass (`/handoff-surface`)

Use whenever shifting work between **`agy` CLI** (backend/SQL/firmware/simulator/headless audits) and **Antigravity IDE** (portal/mobile UI, `/generative_ui`, live `/browser` visual testing, `customer-india` walkthroughs).

1. **Close Completed Tickets**: Mark any `[OPEN]` ticket in `.agents/handoff/MAILBOX.md` that this session just fulfilled as `[DONE]`.
2. **Write New Target Ticket**: Append a concise `### [OPEN] YYYY-MM-DD — <Short Title>` entry to `.agents/handoff/MAILBOX.md` containing:
   - `FROM`: current surface & agent (`CLI @sr-backend-go` or `IDE @sr-client-ux`)
   - `FOR`: destination surface, agent, and model tier (`IDE @customer-india (Carbon)` or `CLI @qa-verifier (Carbon)`)
   - `SNAPSHOT`: commit/branch, modified paths, test commands run & exit statuses
   - `ACTION`: exact check, URL/viewport (`1280x720` / `360x800`), or command required
3. **Update `STATE.json`**: Set `active_writer_surface` to `"none"` (or the receiving surface) and update `recommended_next` (`surface`, `agent`, `model`, `effort`, `prompt`).
4. **Reply**: Confirm the handoff in ≤5 lines and emit the ready-to-paste command in `### Next Step`.
