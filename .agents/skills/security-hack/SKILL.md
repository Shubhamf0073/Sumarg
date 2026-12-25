---
name: security-hack
description: "Run security-hacker (Gemini Carbon) for adversarial defensive source-code auditing across RLS tenant isolation, guardian 404 scoping, BYPASSRLS queries, auth/CSRF, MQTT broker trust, and DPDP privacy."
---
# Adversarial AppSec & Threat-Modeling Code Audit (`/security-hack`)

Requires **Gemini Carbon (`gemini-4-carbon`, High effort)** running as `security-hacker` (strictly defensive source-code vulnerability auditing; zero weaponized payloads, exploit scripts, or live-network probing).

1. **Trace Trust Boundaries in Source Code**:
   - **Session & Tenant Isolation**: Verify tenant ID comes solely from `<tenant_id>.<token>` or `bus_units` (never URL, body, header, or MQTT `{tk}`). Check every `platformdb` (`BYPASSRLS`) query in `admin`/`worker`/`ingest` for explicit `tenant_id` filtering and `SECURITY DEFINER` safety.
   - **Guardian & Campus IDOR**: Trace every ID input across `/parent/*`, `/crew/*`, and campus-scoped `/school/*` handlers—confirm active membership checks in SQL and uniform `404 not_found` responses (no `403` or timing leaks).
   - **Feature Switches & Auth**: Verify server-side `auth.SchoolFeatures` `404` enforcement (`M8R.11a`), role escalation barriers (`owner` vs `admin` vs read-only `423`), unrotated crew PIN blocks (`M1.5e`), CSRF (`Origin` + `__Host-sf_csrf`), passkey `sign_count`, and OTP/login rate limits.
   - **MQTT, Files & DPDP**: Audit `{tk}` retained-store caps, `allocated_at`/`installed_at` replay cutoffs on reallocated units, `os.Root` containment on `FILES_DIR`, secret/PII log redaction, and `.agents/approved-deps.txt` + `govulncheck ./...`.
2. **Output**: Findings (`CRITICAL`, `HIGH`, `MEDIUM`) with `path:line`, theoretical vulnerability mechanism, impact, and exact defensive code remediation + two-school regression test specification. End with `### Next Step`.
