---
name: work-task
description: "Orchestrate a Sumarg task end-to-end across collaborative subagents (Neon seniors + Helium juniors) and Carbon verification, resilience, AppSec, and Indian customer gates."
---
# Collaborative Multi-Agent Task Delivery (`/work-task`)

Coordinate the Previa engineering team within step and quota limits (`mgr-eng-lead` default):

1. **Scope & Gate Check**:
   - Inspect `.agents/handoff/STATE.json`, `.agents/handoff/HANDOFF.md`, and `[OPEN]` tickets in `.agents/handoff/MAILBOX.md`.
   - Read the target task row in `docs/08-plan.md` via `bash .agents/scripts/docsec.sh docs/08-plan.md "M8R"`. Never pick parked `[-]` or completed `[x]` tasks.
   - If open product/architecture questions exist (`docs/09`), run `/org-decision` (`exec-cpo` + `exec-cto` on **Gemini Carbon**) before coding.
2. **Helium Recon (`jr-repo-scout`)**:
   - Delegate file, query, handler, and doc-section mapping to `jr-repo-scout` (`Helium`) via `invoke_subagent`.
3. **Parallel Build (`Neon` Seniors + `Helium` Juniors)**:
   - Restate acceptance criteria in 2–3 lines.
   - Dispatch `sr-backend-go`, `sr-client-ux`, or `sr-firmware-hw` (`Neon`) alongside `jr-test-sim` (two-school integration & `rev-r-*` simulator scenarios) and `jr-ui-i18n` (`en`/`gu`/`hi`, `sqlc`/`gen-api`, Biome/TS) (`Helium`).
   - Use `Workspace: "branch"` or `/swarm` when backend and client tracks touch independent files; use `send_message` to iterate with idle subagents without losing their context.
4. **Carbon Defensive Challenge & Assurance Pipeline**:
   - On backend, ingest, protocol, auth, or state-machine changes, run `chaos-breaker` (`/chaos-break`) and `security-hacker` (`/security-hack`) on **Gemini Carbon** and fix all `SEV-0`/`SEV-1` and `CRITICAL`/`HIGH` findings.
   - Run `sec-auditor` and `qa-verifier` (`/review-task` on **Gemini Carbon**) to verify all 10 invariants and test suites.
   - If any user-facing portal, mobile, push-notification, or onboarding flow changed, hand off to **Antigravity IDE** (or run inline on Carbon) for `/customer-verify` (`customer-india`).
5. **Closeout**:
   - Only after all required Carbon gates pass: tick `[x]` in `docs/08-plan.md`, summarize in ≤5 lines, let the `Stop` hook auto-update `.agents/handoff/`, and ask Shubham before committing (`<task id>: <what changed>`). Always end with `### Next Step`.
