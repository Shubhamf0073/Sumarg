---
name: review-task
description: "Run independent Carbon diff and acceptance verification (sec-auditor + qa-verifier) on uncommitted changes or a commit range before closing a [review] task."
---
# Independent Carbon Review Gate (`/review-task`)

Requires **Gemini Carbon (`gemini-4-carbon`, High effort)**.

1. Spawn `sec-auditor` and `qa-verifier` via `invoke_subagent` (or execute their protocols directly if already running as `sec-auditor` on Carbon), passing only the task ID and 2–3 lines of acceptance criteria—let them inspect `git diff` directly.
2. Also invoke `security-hacker` if auth/RLS/MQTT/privacy changed, and `chaos-breaker` if concurrency/ingest/worker loops changed.
3. Address every **BLOCKER** and **MAJOR** (`SEV-0`/`SEV-1`, `CRITICAL`/`HIGH`) finding, re-run `make lint test` (+ `make test-integration` / `make fw-test` / `make sim` as applicable), and record deferred minors in `docs/08-plan.md` (`- [ ]` or `- [-]` with blocker note).
4. Summarize fixes and verification verdicts in ≤6 lines, and end with `### Next Step`.
