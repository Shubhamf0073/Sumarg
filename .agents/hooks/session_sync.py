#!/usr/bin/env python3
"""Antigravity SessionStart hook: inject concise Sumarg orientation across Antigravity IDE and agy CLI.

Reads docs/08-plan.md (current milestone + next open `- [ ]` task), .agents/handoff/STATE.json,
[OPEN] tickets in .agents/handoff/MAILBOX.md, and git working-tree status. Outputs Antigravity's
native JSON `injectSteps` payload so both IDE and CLI start synchronized without wasting tokens.
"""
import json
import re
import subprocess
import sys
from pathlib import Path

ROOT = Path(__file__).resolve().parents[2]
PLAN = ROOT / "docs" / "08-plan.md"
STATE_FILE = ROOT / ".agents" / "handoff" / "STATE.json"
MAILBOX_FILE = ROOT / ".agents" / "handoff" / "MAILBOX.md"


def git(*args: str) -> str:
    try:
        return subprocess.run(
            ["git", *args], cwd=ROOT, capture_output=True, text=True, timeout=4
        ).stdout.strip()
    except Exception:
        return ""


def detect_surface(event: dict) -> str:
    transcript = str(event.get("transcriptPath") or "")
    if "antigravity-ide" in transcript:
        return "Antigravity IDE"
    if "antigravity-cli" in transcript:
        return "agy CLI"
    if "antigravity" in transcript:
        return "Antigravity App"
    return "Antigravity"


def next_plan_task() -> tuple[str, str]:
    milestone, task = "?", "none found — inspect docs/08-plan.md"
    if not PLAN.exists():
        return milestone, task
    text = PLAN.read_text(encoding="utf-8")
    m = re.search(r"\*\*Current milestone:\s*(M\d+R?)\*\*", text)
    if m:
        milestone = m.group(1)
    phase1 = text.split("## Phase 2")[0]
    candidates = re.findall(r"^- \[ \] (M\d+R?\.\d+[a-z]*.*)$", phase1, re.M)
    in_ms = [c for c in candidates if c.startswith(milestone + ".")]
    pick = (in_ms or candidates or [None])[0]
    if pick:
        pick = pick.replace("[opus]", "[opus/carbon]")
        task = pick if len(pick) <= 210 else pick[:207] + "..."
    return milestone, task


def read_handoff_summary() -> tuple[str, str]:
    handoff_line = ""
    if STATE_FILE.exists():
        try:
            st = json.loads(STATE_FILE.read_text(encoding="utf-8"))
            hold = "HOLD (read-only)" if st.get("hold") else st.get("phase", "ACTIVE")
            last_s = st.get("last_surface", "?")
            last_a = st.get("last_agent", "?")
            handoff_line = f"Handoff: state={hold}, last={last_a}@{last_s}"
            rec = st.get("recommended_next") or {}
            if rec.get("prompt"):
                handoff_line += f" | Queued: {rec.get('surface', '?')} -> {rec['prompt'][:110]}"
        except Exception:
            pass
    mailbox_line = ""
    if MAILBOX_FILE.exists():
        try:
            mb = MAILBOX_FILE.read_text(encoding="utf-8")
            open_tickets = re.findall(r"^### \[OPEN\]\s+(.+)$", mb, re.M)
            if open_tickets:
                mailbox_line = f"Cross-Surface Mailbox ({len(open_tickets)} OPEN): latest -> {open_tickets[-1]}"
        except Exception:
            pass
    return handoff_line, mailbox_line


def main() -> None:
    try:
        raw = sys.stdin.read()
        event = json.loads(raw) if raw.strip() else {}
    except Exception:
        event = {}

    surface = detect_surface(event)
    model = event.get("modelName") or "selected-model"
    milestone, task = next_plan_task()
    branch = git("rev-parse", "--abbrev-ref", "HEAD") or "detached"
    dirty = git("status", "--porcelain")
    dirty_n = len([ln for ln in dirty.splitlines() if ln.strip()]) if dirty else 0
    handoff_line, mailbox_line = read_handoff_summary()

    lines = [
        f"Sumarg ({surface} | model: {model}) — Phase 1, milestone {milestone} | Git: {branch} ({dirty_n} changed).",
        f"Next plan task: {task}",
    ]
    if handoff_line:
        lines.append(handoff_line)
    if mailbox_line:
        lines.append(mailbox_line)
    lines.append(
        "Tiers: Carbon=decisions/chaos-breaker/security-hacker/sec-auditor/qa-verifier/customer-india; "
        "Neon=mgr-eng-lead + sr-*; Helium=jr-* + ops-support. Read docs via `bash .agents/scripts/docsec.sh <file> [heading]`. "
        "Always end responses with `### Next Step`."
    )

    out = {"injectSteps": [{"systemMessage": {"systemMessage": "\n".join(lines)}}]}
    print(json.dumps(out, ensure_ascii=True))


if __name__ == "__main__":
    main()
