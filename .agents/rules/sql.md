---
trigger: glob
globs: "backend/queries/**, backend/migrations/**, docs/schema.sql, backend/sqlc.yaml"
description: "PostgreSQL 17 forced-RLS schema, goose migration, and sqlc query rules."
---
# SQL, Migrations & Schema Rules

- **Strict Order**: `docs/schema.sql` → new `backend/migrations/<NNNNN>_<verb>_<thing>.sql` (never edit a committed migration—hook-blocked) → `make sqlc` → `make schema-diff` → Go code. Use `/db-migration` and `.agents/skills/db-migration/rls-template.sql` for every schema change.
- **RLS & Grants**: Tenant queries (`queries/tenant/`) rely on forced RLS (`tenant_id = app_tenant()`), though composite key predicates may include `tenant_id` for index usage. Platform queries (`queries/platform/`) bypass RLS and MUST filter by `tenant_id` explicitly whenever touching tenant data. `sf_app` never gets `DELETE` grants (append-only/audit tables get `SELECT, INSERT` only).
- **Query Shape**: Leading comment naming the screen/action + `-- name: X :one|:many|:exec`. Lists use keyset pagination or `limit+1` (never `COUNT(*)`). Dynamic sort/filter uses allow-listed `CASE`/params, never string-concatenated SQL.
- **Concurrency & Locking**: State-changing writes must be conditional (`WHERE status = $n` or `WHERE version = $n`, 0 rows → `409`). Big-table indexes require `-- +goose NO TRANSACTION` + `CREATE INDEX CONCURRENTLY`; new FKs on large tables use `NOT VALID` + `VALIDATE`.
- **Types**: Money `bigint *_paise` (`CHECK (>= 0)` where non-negative); enums `TEXT + CHECK`; timestamps `timestamptz`.
