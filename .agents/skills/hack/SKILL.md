---
name: hack
description: "Single-prompt Carbon AppSec code auditor (/hack): runs security-hacker on the current diff or active task to uncover RLS, guardian 404 IDOR, BYPASSRLS, MQTT topic, auth/CSRF, and DPDP weaknesses."
---
# Single-Prompt Carbon AppSec Challenger (`/hack`)

Requires **Gemini Carbon (`gemini-4-carbon`, High effort)** as `security-hacker`. Works with zero arguments (`/hack` auto-targets uncommitted `git diff`, or `HEAD` commit if clean) or `/hack <subsystem>`.

1. **Defensive Threat-Modeling & Source Audit**:
   - Trace session tenant derivation (`<tenant_id>.<token>` / `bus_units`), `platformdb` (`BYPASSRLS`) explicit `tenant_id` filters, guardian-to-child and campus `404 not_found` scoping, `auth.SchoolFeatures` `404` gating (`M8R.11a`), role escalation barriers (`owner`/read-only `423`/unrotated PIN `M1.5e`), CSRF/passkey/OTP rate limits, MQTT `{tk}` caps & reallocation replay cutoffs, `os.Root` file containment, DPDP PII redaction, and `.agents/approved-deps.txt` + `govulncheck`.
   - Strictly defensive source-code analysis and local isolation unit tests only (never generate exploit scripts, weaponized payloads, or live-host attacks).
2. **Output**: `CRITICAL` / `HIGH` / `MEDIUM` findings with `path:line`, weakness mechanics, and exact defensive patch + two-school regression test, ending with `### Next Step` (`/next` to fix issues, or `/verify` / `make agy-verify` if clean).
