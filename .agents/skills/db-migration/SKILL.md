---
name: db-migration
description: "Create a PostgreSQL 17 schema change with forced RLS, composite FKs, goose migration, sqlc regeneration, schema-diff check, and Carbon sec-auditor verification."
---
# Database Schema & Migration (`/db-migration`)

Fixed sequence: **`docs/schema.sql` → new `backend/migrations/<NNNNN>_<verb>_<thing>.sql` → `make sqlc` → `make schema-diff` → Go code**. Committed migrations are immutable (hook-enforced).

1. Update `docs/schema.sql` to reflect the target end state.
2. Author `backend/migrations/<next 5-digit number>_<verb>_<thing>.sql` with `-- +goose Up` and `-- +goose Down` (dev-only; production never runs down-migrations). Wrap function bodies in `-- +goose StatementBegin`/`StatementEnd`; use `-- +goose NO TRANSACTION` + `CREATE INDEX CONCURRENTLY` for large indexes, and `NOT VALID` + `VALIDATE` for large FKs.
3. **New Tenant Tables**: Start verbatim from `.agents/skills/db-migration/rls-template.sql` (`tenant_id`, `UNIQUE (tenant_id, id)`, composite FKs, `ENABLE + FORCE ROW LEVEL SECURITY`, `tenant_isolation` policy, `sf_app` without `DELETE` grant). Platform-only tables grant nothing to `sf_app`.
4. **Expand/Contract**: Never drop or rename columns still read by deployed code without a staged release and human approval. Money = `bigint *_paise`; enums = `TEXT + CHECK`; timestamps = `timestamptz`.
5. Run `make migrate && make sqlc && make schema-diff && make test-integration`, then dispatch `sec-auditor` (`Carbon`) before closeout. End with `### Next Step`.
