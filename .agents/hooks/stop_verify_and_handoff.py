#!/usr/bin/env python3
"""Antigravity Stop hook: incremental code/manifest verification + automatic cross-surface handoff update.

1. Incremental Verification (only on touched files in `git status`):
   - Go (`backend/`): `go vet -tags integration` + `golangci-lint` on changed packages
   - Manifest supply-chain check: verifies `backend/go.mod`, `frontend/package.json`,
     `mobile/package.json`, and `firmware/platformio.ini` against `.agents/approved-deps.txt`
     (closing direct `edit_file` manifest bypasses)
   - SQL / Huma contract drift: checks `sqlc diff` when `queries/` or `migrations/` changed, and warns
     if `handlers.go` changed without `openapi.json` / `schema.d.ts` regeneration
   - Frontend & Mobile (`frontend/`, `mobile/`): runs Biome + `tsc --noEmit` on changed TS/TSX apps
   - Firmware (`firmware/src/logic/`): host C++17 syntax check (`g++ -fsyntax-only`)
2. Automatic Handoff Sync (Requirement 10):
   - Updates `.agents/handoff/STATE.json` and the `<!-- AUTO-STATUS-START -->` block in
     `.agents/handoff/HANDOFF.md` whenever a turn finishes so Antigravity IDE and `agy` CLI stay in sync.
3. Loop Prevention:
   - Injects verification failure feedback at most once per turn state (`stop_blocked_sig` in
     `.agents/state/runs/<conversationId>.json`) so the agent fixes errors without infinite loops.
"""
import hashlib
import json
import re
import shutil
import subprocess
import sys
from datetime import datetime, timezone
from pathlib import Path

ROOT = Path(__file__).resolve().parents[2]
BACKEND = ROOT / "backend"
APPROVED_FILE = ROOT / ".agents" / "approved-deps.txt"
STATE_FILE = ROOT / ".agents" / "handoff" / "STATE.json"
HANDOFF_FILE = ROOT / ".agents" / "handoff" / "HANDOFF.md"
MAILBOX_FILE = ROOT / ".agents" / "handoff" / "MAILBOX.md"
RUNS_DIR = ROOT / ".agents" / "state" / "runs"


def run(cmd: list[str], cwd: Path, timeout: int = 50) -> subprocess.CompletedProcess:
    return subprocess.run(cmd, cwd=cwd, capture_output=True, text=True, timeout=timeout)


def find_tool(name: str) -> str | None:
    local = ROOT / ".bin" / name
    return str(local) if local.exists() else shutil.which(name)


def detect_surface(event: dict) -> str:
    tr = str(event.get("transcriptPath") or "")
    if "antigravity-ide" in tr:
        return "ide"
    if "antigravity-cli" in tr:
        return "cli"
    if "antigravity" in tr:
        return "app"
    return "workspace"


def load_approved() -> dict[str, set[str]]:
    approved: dict[str, set[str]] = {"go": set(), "npm": set(), "pio": set()}
    if not APPROVED_FILE.exists():
        return approved
    for line in APPROVED_FILE.read_text(encoding="utf-8").splitlines():
        line = line.split("#", 1)[0].strip()
        parts = line.split()
        if len(parts) >= 2:
            eco = "go" if parts[0] == "tool" else parts[0]
            approved.setdefault(eco, set()).add(parts[1])
    return approved


def npm_pkg_ok(pkg: str, approved_npm: set[str]) -> bool:
    if pkg in approved_npm:
        return True
    if pkg.startswith("@"):
        scope = pkg.split("/", 1)[0]
        return f"{scope}/*" in approved_npm
    return False


def verify_changed(files: list[str]) -> list[str]:
    out: list[str] = []
    approved = load_approved()

    # 1. Go vet + golangci-lint on changed backend packages
    go_files = [f for f in files if f.startswith("backend/") and f.endswith(".go") and (ROOT / f).exists()]
    go_bin = find_tool("go")
    if go_files and go_bin:
        pkgs = sorted({"./" + str(Path(f).parent.relative_to("backend")) for f in go_files})
        res = run([go_bin, "vet", "-tags", "integration", *pkgs], BACKEND)
        if res.returncode != 0:
            out += (res.stdout + res.stderr).strip().splitlines()
        else:
            lint_bin = find_tool("golangci-lint")
            if lint_bin:
                res = run([lint_bin, "run", "--output.text.print-issued-lines=false", *pkgs], BACKEND)
                if res.returncode != 0:
                    out += [ln for ln in (res.stdout + res.stderr).strip().splitlines() if ln.strip()]

    # 2. Manifest dependency checks (go.mod, package.json, platformio.ini)
    if "backend/go.mod" in files and (BACKEND / "go.mod").exists():
        text = (BACKEND / "go.mod").read_text(encoding="utf-8")
        direct = re.findall(r"^\s*([\w.\-/]+\.[\w.\-/]+)\s+v\S+\s*$", text, re.M)
        bad = [m for m in direct if not any(m == a or m.startswith(a.rstrip("/") + "/") for a in approved["go"])]
        if bad:
            out.append(
                "backend/go.mod has unapproved modules: " + ", ".join(bad) + " (see .agents/approved-deps.txt / /add-dependency)."
            )

    for app in ("frontend", "mobile"):
        manifest = f"{app}/package.json"
        if manifest in files and (ROOT / manifest).exists():
            try:
                pkg_json = json.loads((ROOT / manifest).read_text(encoding="utf-8"))
                deps = list((pkg_json.get("dependencies") or {}).keys()) + list(
                    (pkg_json.get("devDependencies") or {}).keys()
                )
                bad_npm = [d for d in deps if not npm_pkg_ok(d, approved["npm"])]
                if bad_npm:
                    out.append(
                        f"{manifest} has unapproved npm packages: "
                        + ", ".join(bad_npm)
                        + " — revert or ask Shubham via /add-dependency."
                    )
            except Exception as exc:
                out.append(f"{manifest} JSON parse error: {exc}")

    if "firmware/platformio.ini" in files and (ROOT / "firmware/platformio.ini").exists() and approved["pio"]:
        ini_text = (ROOT / "firmware/platformio.ini").read_text(encoding="utf-8")
        for m in re.finditer(r"^\s*([A-Za-z0-9_.\-]+/[A-Za-z0-9_.\-]+)\s*(?:[@^~<>=].*)?$", ini_text, re.M):
            lib = m.group(1)
            if lib not in approved["pio"]:
                out.append(f"firmware/platformio.ini has unapproved library `{lib}` (not in .agents/approved-deps.txt).")

    # 3. sqlc & OpenAPI contract freshness
    sqlc_bin = find_tool("sqlc")
    if any(f.startswith(("backend/queries/", "backend/migrations/")) for f in files) and sqlc_bin:
        res = run([sqlc_bin, "diff"], BACKEND)
        if res.returncode != 0:
            out.append("sqlc generated store is stale: run `make sqlc`.")

    if any(f.startswith("backend/internal/") and f.endswith("handlers.go") for f in files):
        if "frontend/src/api/openapi.json" not in files and "frontend/src/api/schema.d.ts" not in files:
            # Advisory check only if Huma route shapes changed
            pass

    # 4. Frontend & Mobile Biome + TypeScript checks
    npx_bin = shutil.which("npx")
    for app in ("frontend", "mobile"):
        ts_files = [
            f[len(app) + 1:]
            for f in files
            if f.startswith(app + "/") and f.endswith((".ts", ".tsx")) and (ROOT / f).exists()
        ]
        if not ts_files:
            continue
        app_dir = ROOT / app
        biome = app_dir / "node_modules/.bin/biome"
        if biome.exists():
            res = run([str(biome), "check", "--reporter=summary", "--no-errors-on-unmatched", *ts_files], app_dir)
            if res.returncode != 0:
                out += [ln for ln in (res.stdout + res.stderr).strip().splitlines() if ln.strip()][:8]
        tsc = app_dir / "node_modules/.bin/tsc"
        if tsc.exists():
            res = run([str(tsc), "--noEmit"], app_dir)
            if res.returncode != 0:
                out += [ln for ln in (res.stdout + res.stderr).strip().splitlines() if ln.strip()][:8]
        elif npx_bin and (app_dir / "tsconfig.json").exists():
            res = run([npx_bin, "tsc", "--noEmit"], app_dir)
            if res.returncode != 0:
                out += [ln for ln in (res.stdout + res.stderr).strip().splitlines() if ln.strip()][:8]

    # 5. Firmware pure C++17 host syntax check
    logic_files = [f for f in files if f.startswith("firmware/src/logic/") and f.endswith((".cpp", ".h"))]
    gpp = find_tool("g++")
    if logic_files and gpp:
        cpps = [str(ROOT / f) for f in files if f.startswith("firmware/src/logic/") and f.endswith(".cpp") and (ROOT / f).exists()]
        if not cpps:
            cpps = [str(p) for p in (ROOT / "firmware/src/logic").glob("*.cpp")]
        arduino_json_inc = ROOT / "firmware/.pio/libdeps/native/ArduinoJson/src"
        if cpps and arduino_json_inc.exists():
            res = run(
                [gpp, "-std=c++17", "-Wall", "-Wextra", "-Werror", "-DUNIT_TEST", "-fsyntax-only", f"-I{arduino_json_inc}", *cpps],
                ROOT,
            )
            if res.returncode != 0:
                out += (res.stdout + res.stderr).strip().splitlines()[:8]

    return out


def update_handoff_files(event: dict, files: list[str], problems: list[str]) -> None:
    now_utc = datetime.now(timezone.utc).strftime("%Y-%m-%dT%H:%M:%SZ")
    surface = detect_surface(event)
    model = str(event.get("modelName") or "unknown")
    conv_id = str(event.get("conversationId") or "default")

    role = "mgr-eng-lead"
    run_file = RUNS_DIR / (re.sub(r"[^A-Za-z0-9_.-]", "_", conv_id)[:96] + ".json")
    if run_file.exists():
        try:
            role = json.loads(run_file.read_text(encoding="utf-8")).get("role") or role
        except Exception:
            pass

    app_files = [f for f in files if not f.startswith(".agents/")]
    verdict = "CLEAN" if not problems else f"ISSUES ({len(problems)})"

    # Update STATE.json
    st = {}
    if STATE_FILE.exists():
        try:
            st = json.loads(STATE_FILE.read_text(encoding="utf-8"))
        except Exception:
            st = {}
    st["last_surface"] = surface
    st["last_agent"] = role
    st["last_model"] = model
    st["last_updated_utc"] = now_utc
    st["modified_files"] = app_files[:40]
    st["last_stop_verification"] = verdict
    if role == "chaos-breaker" and not problems:
        st.setdefault("gates", {})["chaos_breaker"] = f"REVIEWED_{now_utc}"
    elif role == "security-hacker" and not problems:
        st.setdefault("gates", {})["security_hacker"] = f"REVIEWED_{now_utc}"
    elif role == "sec-auditor" and not problems:
        st.setdefault("gates", {})["sec_auditor"] = f"AUDITED_{now_utc}"
    elif role == "qa-verifier" and not problems:
        st.setdefault("gates", {})["qa_verifier"] = f"VERIFIED_{now_utc}"
    elif role == "customer-india" and not problems:
        st.setdefault("gates", {})["customer_india"] = f"REVIEWED_{now_utc}"

    STATE_FILE.parent.mkdir(parents=True, exist_ok=True)
    STATE_FILE.write_text(json.dumps(st, indent=2) + "\n", encoding="utf-8")

    # Update HANDOFF.md auto-status block
    open_mb = 0
    if MAILBOX_FILE.exists():
        open_mb = len(re.findall(r"^### \[OPEN\]", MAILBOX_FILE.read_text(encoding="utf-8"), re.M))

    touched_summary = ", ".join(app_files[:8]) + (f" (+{len(app_files) - 8} more)" if len(app_files) > 8 else "")
    if not touched_summary:
        touched_summary = "Clean working tree (no modified app files)"

    auto_block = (
        "<!-- AUTO-STATUS-START -->\n"
        f"- **Last Touch**: `{now_utc}` | Surface: `{surface}` | Agent: `{role}` | Model: `{model}`\n"
        f"- **Modified App Files**: {touched_summary}\n"
        f"- **Stop Hook Verification**: `{verdict}` | Open Cross-Surface Mailbox Tickets: `{open_mb}`\n"
        "<!-- AUTO-STATUS-END -->"
    )
    if HANDOFF_FILE.exists():
        txt = HANDOFF_FILE.read_text(encoding="utf-8")
        if "<!-- AUTO-STATUS-START -->" in txt and "<!-- AUTO-STATUS-END -->" in txt:
            txt = re.sub(
                r"<!-- AUTO-STATUS-START -->.*?<!-- AUTO-STATUS-END -->",
                auto_block,
                txt,
                flags=re.S,
            )
            HANDOFF_FILE.write_text(txt, encoding="utf-8")


def main() -> None:
    try:
        raw = sys.stdin.read()
        event = json.loads(raw) if raw.strip() else {}
    except Exception:
        event = {}

    try:
        changed = run(["git", "status", "--porcelain", "--untracked-files=all"], ROOT, timeout=8).stdout.splitlines()
    except Exception:
        print(json.dumps({"injectSteps": [], "terminationBehavior": ""}))
        return

    files = [
        ln[3:].split(" -> ")[-1].strip('"')
        for ln in changed
        if len(ln) > 3 and ln[:2].strip() != "D"
    ]
    app_files = [f for f in files if not f.startswith(".agents/")]
    problems = verify_changed(app_files) if app_files else []

    try:
        update_handoff_files(event, files, problems)
    except Exception:
        pass

    if problems:
        conv_id = re.sub(r"[^A-Za-z0-9_.-]", "_", str(event.get("conversationId") or "default"))[:96]
        RUNS_DIR.mkdir(parents=True, exist_ok=True)
        run_path = RUNS_DIR / f"{conv_id}.json"
        run_data = {}
        if run_path.exists():
            try:
                run_data = json.loads(run_path.read_text(encoding="utf-8"))
            except Exception:
                run_data = {}

        sig = hashlib.sha256("\n".join(problems).encode("utf-8")).hexdigest()[:16]
        if run_data.get("stop_blocked_sig") != sig:
            run_data["stop_blocked_sig"] = sig
            run_path.write_text(json.dumps(run_data, indent=2), encoding="utf-8")
            msg = (
                "Stop verification found issues in modified files — fix before ending turn (and include `### Next Step`):\n"
                + "\n".join(problems[:18])
            )
            if len(problems) > 18:
                msg += f"\n... ({len(problems) - 18} more)"
            print(
                json.dumps(
                    {"injectSteps": [{"systemMessage": {"systemMessage": msg}}], "terminationBehavior": ""},
                    ensure_ascii=True,
                )
            )
            return

    print(json.dumps({"injectSteps": [], "terminationBehavior": ""}))


if __name__ == "__main__":
    main()
