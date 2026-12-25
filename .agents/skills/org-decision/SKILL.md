---
name: org-decision
description: "Convene higher management (exec-cpo + exec-cto on Gemini Carbon) to resolve product-vs-organization trade-offs, ADRs (docs/02), unit economics (docs/10), and open questions (docs/09)."
---
# Higher-Management Decision Board (`/org-decision`)

Requires **Gemini Carbon (`gemini-4-carbon`, High effort)**. Aligns Previa Softwares' organizational constraints with Sumarg's product direction.

1. **Gather Ground Truth (≤5 steps)**:
   - Spawn `jr-repo-scout` (`Helium`) to pull the exact relevant sections from `docs/02-architecture.md`, `docs/05-domain-rules.md`, `docs/08-plan.md`, `docs/09-open-questions.md`, `docs/10-costs.md`, and current implementation files.
2. **Dual Executive Evaluation**:
   - **`exec-cpo` Lens (Product, Market & Unit Economics)**: Impact on the `₹1,000/student/year` (GST-inclusive) 12-month margin, KSV 32-bus pilot timeline, school onboarding/support workload, DPDP child-privacy liability, and parent/transport-desk trust (`DR-01..DR-08`).
   - **`exec-cto` Lens (Architecture, Reliability & Security)**: Impact on Sumarg's 10 invariants, single edge-server operations (`ThinkEdge SE100`), Rev R ESP32-S3-MINI-1-N8 constraints, AIS-140 vendor decoupling, and Phase 1 simplicity.
3. **Deliverable**:
   - Present 2–3 concrete options with explicit cost/risk trade-offs, one **Recommended Ruling**, exact `docs/02` or `docs/09` lines to update once Shubham confirms, and the downstream build directive for `@mgr-eng-lead`. Never commit spend or external vendor terms autonomously. End with `### Next Step`.
