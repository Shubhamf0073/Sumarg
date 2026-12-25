---
name: preflight
description: "Run Sumarg's complete pre-release CI gate locally in fast-fail order (lint, sqlc, gen-api, schema-diff, two-school integration, govulncheck, portal/mobile builds, Carbon review status)."
---
# Pre-Release Fast-Fail Gate (`/preflight`)

Best executed in **`agy` CLI** (`./tools/agy/run.sh`). Run sequentially and stop at the first failure (reporting command + ≤15 lines):

1. `make lint` (`golangci-lint` incl. `depguard` RLS boundaries + Biome)
2. `make sqlc && git diff --exit-code backend/internal/store`
3. `make gen-api && git diff --exit-code frontend/src/api mobile/src/api`
4. `make schema-diff` (goose migrations match `docs/schema.sql`)
5. `make test && make test-integration` (delegate long output summarization to `jr-test-sim` on `Helium`)
6. `make fw-test` (host C++17 firmware logic suite)
7. `cd backend && ../.bin/govulncheck ./...` (if installed via `make tools`)
8. `cd frontend && npm run typecheck && npm run build` (verify `/admin`, maps, and reports stay lazy chunks)
9. `cd mobile && npm run typecheck && npm test`
10. Check `.agents/handoff/STATE.json` gates (`sec_auditor`, `qa_verifier`, `chaos_breaker`, `security_hacker`, `customer_india`).

Finish with `PREFLIGHT: READY | NOT READY (<first failing step>)` and `### Next Step`.
