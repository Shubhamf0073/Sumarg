---
name: verify
description: "Single-prompt Carbon compliance & QA gate (/verify): runs sec-auditor + qa-verifier on the current changes (10 invariants, sqlc/gen-api/schema-diff freshness, lint, two-school & simulator tests)."
---
# Single-Prompt Carbon Verification Gate (`/verify`)

Requires **Gemini Carbon (`gemini-4-carbon`, High effort)**. Best run in **`agy` CLI** (`make agy-verify`) so full Go/Postgres/Simulator test suites execute locally. Works with zero arguments.

1. **Compliance Audit (`sec-auditor`)**: Inspect `git diff` against all 10 Sumarg invariants, `.agents/skills/db-migration/rls-template.sql`, additive v1 MQTT protocol schemas, and `.agents/approved-deps.txt`.
2. **Independent QA Execution (`qa-verifier`)**:
   - Check `make sqlc`, `make gen-api`, and `make schema-diff` freshness.
   - Run `make lint`, `make test`, `make test-integration` (when dev DB is up), `make fw-test`, and affected `make sim SCENARIO=rev-r-*` scenarios.
   - Verify portal (`npm run build`) and mobile (`npm test`) if touched.
3. **Verdict & Routing**: Emit `VERDICT: PASS | FIX FIRST` with exact `path:line` blockers. If user-facing UI/UX or notifications changed, route `### Next Step` to **Antigravity IDE** (`/customer`); if backend-only and clean, route `### Next Step` to `/ship` (`make agy-ship`).
