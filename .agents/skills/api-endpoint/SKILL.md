---
name: api-endpoint
description: "Add or update an HTTP endpoint across /school, /parent, /crew, or /api/admin—Huma operation, service tx, sqlc queries, 404 scope checks, two-school tests, and OpenAPI TS codegen."
---
# HTTP Endpoint Implementation (`/api-endpoint`)

1. **Contract First (`docs/04-api.md`)**: Inspect via `bash .agents/scripts/docsec.sh docs/04-api.md "<area>"` and document route, role permission, and JSON shape first.
2. **SQL (`backend/queries/{tenant,platform}/<module>.sql`)**: One leading comment naming the screen/action; tenant queries rely on forced RLS (`platform/` queries filter by `tenant_id` explicitly); allow-listed sort keys; `limit+1` paging. Run `make sqlc`.
3. **Huma Handler (`handlers.go`)**: `huma.Register` with `<module>-<verb>`, `perms.Require(...)`, validation tags (`maxLength`, `pattern`, `enum`, `minimum`), `money.Paise` integer paise fields, and zero business logic. `GET` runs in `InTenantReadOnly`; mutations use non-GET methods (`auth.RequireWrite` → `423 tenant_read_only` on suspended schools).
4. **Service (`service.go`)**: Use request tx from `ctx`; enforce guardian-to-child / campus membership (`out of scope → 404 not_found`, never `403`) and `auth.SchoolFeatures` switches (`M8R.11a`); conditional `WHERE status/version` writes (`0 rows → 409`); `audit.Record` + `notifications` rows in the same tx; honor `Idempotency-Key` on app mutations.
5. **Verification & Codegen**: Add two-school + two-campus + cross-guardian `404` integration tests (`-tags integration`), update `parent_scope_integration_test.go` walker if `/parent/*`, and run `make gen-api` (`frontend/src/api/` + `mobile/src/api/`). End with `### Next Step`.
