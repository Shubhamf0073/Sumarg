---
name: release
description: "Prepare, tag, and monitor a Sumarg release after /preflight passes, respecting the IST deploy window and human push approval."
---
# Release Tag & Rollout (`/release`)

1. Verify `/preflight` passed on `HEAD` and all Carbon gates (`sec-auditor`, `qa-verifier`, `customer-india`) are green in `.agents/handoff/STATE.json`.
2. Check deploy window: outside `09:00–21:00 IST` unless Shubham explicitly overrides (`docs/06 §6`).
3. Summarize `git log --oneline <last-tag>..HEAD` in ≤8 lines, flagging any `backend/migrations/` files (expand-only; production never runs down-migrations) and config changes in `infra/*.example`.
4. **Stop and ask Shubham** before running `git tag vX.Y.Z && git push origin vX.Y.Z`.
5. Post-push monitoring checklist: GitHub Actions workflow, `/api/healthz`, `/admin` worker & unit heartbeats, and rollback command (`deploy.sh rollback`). End with `### Next Step`.
