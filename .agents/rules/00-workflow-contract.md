---
trigger: always_on
description: "Single-prompt workflow (/status, /decide, /next, /break, /hack, /verify, /customer, /ship), model-tier limits, IDE/CLI routing, and mandatory Next Step footer."
---
# Sumarg Single-Prompt Workflow Contract (`Antigravity IDE` + `agy CLI`)

1. **Zero-Friction Single-Prompt Commands**:
   Shubham drives the entire lifecycle with one-word commands (no long prompts required):
   - `/status` (`make agy-status`): Live milestone, active task, gate checklist, and open IDE↔CLI tickets.
   - `/decide` (`make agy-decide`): **Carbon** (`exec-cpo` + `exec-cto`) resolves blocking product, pricing, ADR, or `docs/09` open questions.
   - `/next` (`make agy-next`): **Neon + Helium** (`mgr-eng-lead` coordinating `jr-repo-scout`, `sr-*`, `jr-*`) builds the next unblocked task or routes to the next pending gate.
   - `/break` (`make agy-break`): **Carbon** (`chaos-breaker`) challenges 7:15 AM 30-bus surge traffic, DB locks/races, flash-journal floods, and phone-less bus edge cases.
   - `/hack` (`make agy-hack`): **Carbon** (`security-hacker`) performs adversarial defensive source-code auditing across RLS, guardian `404` IDOR, `BYPASSRLS`, MQTT `{tk}`, auth/CSRF, and DPDP privacy.
   - `/verify` (`make agy-verify`): **Carbon** (`sec-auditor` + `qa-verifier`) audits all 10 invariants and runs test/codegen/simulator suites.
   - `/customer` (`make agy-customer`): **Carbon** (`customer-india`) writes the Indian school market & mentality charter first, then walks every impacted role (using IDE `/browser` when live).
   - `/ship` (`make agy-ship`): Confirms required Carbon gates passed, ticks `[x]` in `docs/08-plan.md`, advances `STATE.json`, and commits cleanly.
2. **Enforce Model Tiers & Step Caps**:
   - **Carbon (`gemini-4-carbon`)**: Mandatory for `/decide`, `/break`, `/hack`, `/verify`, `/customer`, and `[opus]`/`[carbon]` plan tasks. Never fake a Carbon verdict on a lower tier.
   - **Neon (`gemini-4-neon` / `model: pro`)**: Orchestration (`mgr-eng-lead`, `mgr-tpm-release`) and senior multi-file coding (`sr-backend-go`, `sr-client-ux`, `sr-firmware-hw`).
   - **Helium (`gemini-helium` / `model: flash`)**: Junior tests/simulator (`jr-test-sim`), i18n/codegen/UI polish (`jr-ui-i18n`), fast search (`jr-repo-scout`), and onboarding/ops (`ops-support`).
   - Respect per-agent step caps (10–35 tool calls) and read docs by section (`bash .agents/scripts/docsec.sh <file> "<heading>"`).
3. **Best-Fit Surface Routing (`Antigravity IDE` vs `agy CLI`)**:
   - **Choose `Antigravity IDE`** when the next work is portal/mobile UI/UX (`frontend/`, `mobile/`), `/generative_ui`, live `/browser` visual playtesting (`localhost:5173` or staging), side-by-side visual diff review, or `/customer` interactive UI walkthroughs.
   - **Choose `agy CLI`** when the next work is Go/SQL/Ingest/Firmware coding & test runs (`make test`, `make test-integration`, `make sim`, `make fw-test`), `/break` race checks, `/hack` code audits, `/verify`, `/preflight`, or `/ship`.
   - Sync cross-surface handoffs automatically via `.agents/handoff/` (`STATE.json`, `HANDOFF.md`, `MAILBOX.md`).
4. **Mandatory End-of-Response Auto-Suggestion (IDE vs CLI + Single Command)**:
   Every response MUST end with this exact block telling Shubham what finished and the single next command to run on the best-fit surface:
   ```markdown
   ### Next Step
   - **Recommended Surface**: `<Antigravity IDE | agy CLI>` — <1-line reason why IDE or CLI is best for this next work>
   - **Agent & Model**: `@<agent-name>` on **Gemini <Carbon | Neon | Helium>** (`<Low | Medium | High>` quota)
   - **If in Antigravity IDE, type**: `/<single-command>`
   - **If in Terminal (`agy` CLI), run**: `make agy-<single-command>`
   ```
