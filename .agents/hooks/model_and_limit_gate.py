#!/usr/bin/env python3
"""Antigravity PreInvocation & PreToolUse hook: enforces Carbon model gates and per-agent step limits.

1. Carbon Governance: Roles/workflows requiring Gemini Carbon (`exec-cto`, `exec-cpo`, `chaos-breaker`,
   `security-hacker`, `sec-auditor`, `qa-verifier`, `customer-india`, and single-prompt commands
   `/decide`, `/break`, `/hack`, `/verify`, `/customer`, `/org-decision`, `/chaos-break`, `/security-hack`,
   `/customer-verify`, `/review-task`) warn on PreInvocation if `modelName` is not Carbon and block
   ADR/security/cost closeout edits on PreToolUse unless running on Carbon.
2. Step & Quota Protection: Tracks cumulative tool calls and model invocations per `conversationId`
   under `.agents/state/runs/<id>.json`. Injects an 80% budget wrap-up notice and hard-denies tool
   calls past 100% of the active role's step cap (overridable via `SUMARG_MAX_TOOLS`).
"""
import json
import os
import re
import sys
from datetime import datetime, timezone
from pathlib import Path

ROOT = Path(__file__).resolve().parents[2]
STATE_FILE = ROOT / ".agents" / "handoff" / "STATE.json"
RUNS_DIR = ROOT / ".agents" / "state" / "runs"

CARBON_ROLES = {
    "exec-cto",
    "exec-cpo",
    "chaos-breaker",
    "security-hacker",
    "sec-auditor",
    "qa-verifier",
    "customer-india",
}
SKILL_TO_ROLE = (
    ("/decide", "exec-cpo"),
    ("/org-decision", "exec-cpo"),
    ("/break", "chaos-breaker"),
    ("/chaos-break", "chaos-breaker"),
    ("/hack", "security-hacker"),
    ("/security-hack", "security-hacker"),
    ("/customer-verify", "customer-india"),
    ("/customer", "customer-india"),
    ("/verify", "sec-auditor"),
    ("/review-task", "sec-auditor"),
    ("/next", "mgr-eng-lead"),
    ("/work-task", "mgr-eng-lead"),
    ("/ship", "mgr-eng-lead"),
    ("/status", "mgr-tpm-release"),
)
CARBON_SKILL_PREFIXES = (
    "/decide",
    "/org-decision",
    "/break",
    "/chaos-break",
    "/hack",
    "/security-hack",
    "/verify",
    "/review-task",
    "/customer",
    "/customer-verify",
)
CARBON_PROTECTED_DOCS = {
    "docs/02-architecture.md",
    "docs/07-security.md",
    "docs/10-costs.md",
}

DEFAULT_LIMITS = {
    "jr-repo-scout": 10,
    "exec-cto": 15,
    "exec-cpo": 15,
    "ops-support": 18,
    "jr-test-sim": 20,
    "jr-ui-i18n": 20,
    "mgr-tpm-release": 20,
    "qa-verifier": 20,
    "chaos-breaker": 25,
    "security-hacker": 25,
    "sec-auditor": 25,
    "customer-india": 25,
    "mgr-eng-lead": 30,
    "sr-firmware-hw": 30,
    "sr-backend-go": 35,
    "sr-client-ux": 35,
    "default": 30,
}


def load_limits() -> dict[str, int]:
    limits = dict(DEFAULT_LIMITS)
    if STATE_FILE.exists():
        try:
            st = json.loads(STATE_FILE.read_text(encoding="utf-8"))
            for k, v in (st.get("step_limits") or {}).items():
                if isinstance(v, int) and v > 0:
                    limits[k] = v
        except Exception:
            pass
    return limits


def has_skill_token(prompt: str, token: str) -> bool:
    return bool(re.search(r"(?:^|\s)" + re.escape(token) + r"(?:\s|$)", prompt))


def detect_role(event: dict, run_state: dict) -> tuple[str, bool]:
    env_role = os.environ.get("SUMARG_AGENT_ROLE", "").strip()
    prompt = str(event.get("lastUserInput") or "")
    role = env_role or ""

    m = re.search(
        r"@(exec-cto|exec-cpo|mgr-eng-lead|mgr-tpm-release|sr-backend-go|sr-client-ux|sr-firmware-hw|"
        r"jr-test-sim|jr-ui-i18n|jr-repo-scout|chaos-breaker|security-hacker|sec-auditor|qa-verifier|"
        r"customer-india|ops-support)\b",
        prompt,
    )
    if m:
        role = m.group(1)
    elif not role:
        for sk, mapped in SKILL_TO_ROLE:
            if has_skill_token(prompt, sk):
                role = mapped
                break
    if not role:
        role = run_state.get("role") or "default"

    needs_carbon = (role in CARBON_ROLES) or any(has_skill_token(prompt, sk) for sk in CARBON_SKILL_PREFIXES)
    return role, needs_carbon


def is_carbon_model(model_name: str) -> bool:
    if not model_name:
        return True
    low = model_name.lower()
    return "carbon" in low or "opus" in low


def safe_conv_id(raw_id: str) -> str:
    cleaned = re.sub(r"[^A-Za-z0-9_.-]", "_", raw_id or "local_default")
    return cleaned[:96] or "local_default"


def load_run(conv_id: str) -> tuple[Path, dict]:
    RUNS_DIR.mkdir(parents=True, exist_ok=True)
    p = RUNS_DIR / f"{safe_conv_id(conv_id)}.json"
    if p.exists():
        try:
            return p, json.loads(p.read_text(encoding="utf-8"))
        except Exception:
            pass
    return p, {"tool_calls": 0, "turn_tool_calls": 0, "invocations": 0, "last_input": "", "warned_80": False}


def save_run(path: Path, data: dict) -> None:
    try:
        data["updated_utc"] = datetime.now(timezone.utc).strftime("%Y-%m-%dT%H:%M:%SZ")
        path.write_text(json.dumps(data, indent=2), encoding="utf-8")
    except Exception:
        pass


def main() -> None:
    try:
        raw = sys.stdin.read()
        event = json.loads(raw) if raw.strip() else {}
    except Exception:
        print(json.dumps({"decision": "allow"}))
        return

    hook_event = event.get("hookEventName", "")
    conv_id = str(event.get("conversationId") or "default")
    model_name = str(event.get("modelName") or "")
    last_input = str(event.get("lastUserInput") or "")

    run_path, run_state = load_run(conv_id)
    if last_input and last_input != run_state.get("last_input"):
        run_state["last_input"] = last_input
        run_state["turn_tool_calls"] = 0
        run_state["warned_80"] = False

    role, needs_carbon = detect_role(event, run_state)
    run_state["role"] = role
    limits = load_limits()
    env_cap = os.environ.get("SUMARG_MAX_TOOLS", "").strip()
    cap = int(env_cap) if env_cap.isdigit() and int(env_cap) > 0 else limits.get(role, limits["default"])

    if hook_event == "PreInvocation":
        run_state["invocations"] = int(run_state.get("invocations", 0)) + 1
        save_run(run_path, run_state)
        msgs = []
        if needs_carbon and not is_carbon_model(model_name):
            msgs.append(
                f"CARBON GOVERNANCE GATE: Active command/agent '{role}' requires Gemini Carbon "
                f"(gemini-4-carbon), but active model is '{model_name}'. Do NOT finalize an executive "
                "ruling, security/resilience sign-off, or Indian customer verdict on this model—flag "
                "the mismatch and suggest switching the IDE picker to Gemini Carbon or running the "
                "matching `make agy-*` Carbon command in `### Next Step`."
            )
        used = int(run_state.get("turn_tool_calls", 0))
        if used >= int(cap * 0.8) and not run_state.get("warned_80"):
            run_state["warned_80"] = True
            save_run(run_path, run_state)
            msgs.append(
                f"STEP LIMIT NOTICE ({used}/{cap} tool calls used for '{role}'): Wrap up your current "
                "check, avoid broad searches, and prepare your summary + `### Next Step`."
            )
        inject = [{"systemMessage": {"systemMessage": m}} for m in msgs]
        print(json.dumps({"injectSteps": inject, "terminationBehavior": ""}, ensure_ascii=True))
        return

    if hook_event == "PreToolUse":
        tool = (event.get("toolCall") or {}).get("name") or event.get("tool_name") or ""
        args = (event.get("toolCall") or {}).get("args") or event.get("tool_input") or {}

        if tool in ("edit_file", "write_file") and not is_carbon_model(model_name):
            raw_path = str(args.get("Path") or args.get("file_path") or "")
            if raw_path:
                cwd = Path(event.get("cwd") or ROOT)
                full = (Path(raw_path) if Path(raw_path).is_absolute() else (cwd / raw_path)).resolve()
                try:
                    rel = full.relative_to(ROOT).as_posix()
                except ValueError:
                    rel = raw_path
                if rel in CARBON_PROTECTED_DOCS:
                    print(
                        json.dumps(
                            {
                                "decision": "deny",
                                "reason": (
                                    f"Carbon Governance Gate: Editing {rel} requires Gemini Carbon "
                                    f"(active model: {model_name}). Switch to Gemini Carbon in IDE or run "
                                    "`make agy-decide`."
                                ),
                            }
                        )
                    )
                    return

        used = int(run_state.get("turn_tool_calls", 0)) + 1
        run_state["turn_tool_calls"] = used
        run_state["tool_calls"] = int(run_state.get("tool_calls", 0)) + 1
        save_run(run_path, run_state)

        if used > cap:
            print(
                json.dumps(
                    {
                        "decision": "deny",
                        "reason": (
                            f"Hard step limit reached ({cap} tool calls for role '{role}') to protect your "
                            "5-hour & weekly quota. Stop calling tools, summarize completed work and remaining "
                            "items, and output `### Next Step`."
                        ),
                    }
                )
            )
            return

        print(json.dumps({"decision": "allow"}))
        return

    print(json.dumps({}))


if __name__ == "__main__":
    main()
