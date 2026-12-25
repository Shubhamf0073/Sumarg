---
trigger: glob
globs: "backend/**/*.go, backend/templates/**"
description: "Go 1.27 backend, RLS transaction, Huma handler, and two-school test rules."
---
# Go Backend Rules (`backend/`)

Layout & conventions: `docs/02 §6–7`. Enforced by `golangci-lint` (`depguard`, `forbidigo`, `gosec`, `errorlint`).

- **Packages & DB pools**: `platform/` is product-agnostic (shared with Previa Cargo). `internal/{tenant,parent,driver}/*` run as `sf_app` under forced RLS. Only `internal/admin/*`, `internal/worker`, and `internal/ingest` use `platformdb` (`BYPASSRLS`) and MUST filter by `tenant_id` explicitly in every query. `internal/shared/*` must never import platform-pool packages. `internal/store/*` is `sqlc` output—never edit, and never read `models.go` whole (grep or slice ≤120 lines).
- **Requests & Transactions**: API middleware opens the tx (`db.InTenant` / `db.InTenantReadOnly`); services take `ctx context.Context` first and read the tx from context. Huma handlers define validated input/output structs and call one service method with zero business logic.
- **Errors & Redaction**: Wrap with `%w`. Client errors use `httpx.NewError(status, code, msg)`; other errors map to `500` with `request_id`. Never expose or log `PgError.Detail`, raw SQL, tokens, passwords, PINs, or OTPs. Out-of-scope tenant/campus/guardian IDs always return `404 not_found`.
- **Types & Safety**: Money uses `money.Paise` / `money.BasisPoints` (never float, overflow-safe `money.Sum`); time uses injected `clock.Clock` (IST business dates); tokens use `crypto/rand`; Argon2id hashing runs behind a semaphore of 2. Config comes solely from `platform/config` (no `os.Getenv`, `fmt.Print`, `time.Now`, or outbound `http.Get`).
- **Rev R Domain Integrity**: Reconcile door events + cabin scans atomically with notifications/alerts (`docs/05 §3`); keep declared absence, `not_on_bus` (`M8R.14`), missing-rider reports, and empty-bus `left_on_bus` (`M8R.13`) distinct; enforce `auth.SchoolFeatures` server-side (`M8R.11a`).
- **Tests**: Table-driven; `-tags integration` with **at least two schools** for every data-access path; fake clock (never `time.Sleep`). `go test ./...` must pass without Postgres.
