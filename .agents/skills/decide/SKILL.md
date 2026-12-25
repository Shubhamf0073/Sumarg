---
name: decide
description: "Single-prompt Carbon executive decision (/decide): convenes exec-cpo + exec-cto to resolve open product, pricing, ADR, or M8R edge-case questions for the active task."
---
# Single-Prompt Carbon Executive Decision (`/decide`)

Requires **Gemini Carbon (`gemini-4-carbon`, High effort)**. Works with zero arguments (`/decide` auto-targets the next candidate task in `STATE.json` / `docs/08-plan.md`) or a topic (`/decide M8R.14`).

1. **Auto-Detect Open Questions**: Spawn `jr-repo-scout` (`Helium`) to pull the active task from `docs/08-plan.md` plus its linked entries in `docs/09-open-questions.md`, `docs/05-domain-rules.md`, `docs/02-architecture.md`, and `docs/10-costs.md`.
2. **Dual Executive Ruling (`exec-cpo` + `exec-cto`)**:
   - Evaluate **Product & Organization impact**: `₹1,000/student/yr` 12-month margin, KSV 32-bus pilot timeline, school desk/support load, DPDP liability, phone-less driver buses, and `DR-01..DR-08` state clarity.
   - Evaluate **Architecture & Invariant impact**: forced RLS, single edge-server operations, ESP32-S3-MINI-1-N8 limits, and additive v1 MQTT protocol rules.
3. **Output**: 2–3 crisp options, **1 Recommended Decision**, exact `docs/` lines to record once confirmed, and `### Next Step` pointing straight to `/next` (`make agy-next` in CLI or `/next` in IDE).
