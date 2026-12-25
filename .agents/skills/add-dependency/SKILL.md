---
name: add-dependency
description: "Human-approved supply-chain vetting checklist for adding a Go module, npm package, or PlatformIO library to .agents/approved-deps.txt and docs/02."
---
# Dependency Vetting Checklist (`/add-dependency`)

Hooks (`guard_deps.py`, `guard_security.py`, and `stop_verify_and_handoff.py`) block installing packages or editing manifests unless listed in `.agents/approved-deps.txt` (`docs/07 S15`, anti-slopsquatting).

## Agent Steps (`exec-cto` on Carbon or `sr-*` on Neon)
1. Justify why standard library or already-approved packages in `.agents/approved-deps.txt` cannot solve the problem.
2. Provide the exact package name and verified official repository + registry URL (`pkg.go.dev`, `npmjs.com`, or PlatformIO registry). Never guess URLs.
3. Evaluate maturity (>1 yr), maintainer/ownership stability, permissive license (`MIT`/`BSD`/`Apache-2.0`/`ISC`), install-script absence (npm), and transitive footprint.
4. **Stop without installing or editing manifests**—present the checklist to Shubham.

## Human Owner Steps
- Verify registry/repo match, `govulncheck`/`npm audit` cleanliness, and add one line to `.agents/approved-deps.txt` plus `docs/02 §2` in the same commit. End with `### Next Step`.
