#!/usr/bin/env python3
"""Antigravity PostToolUse(edit_file|write_file): auto-format changed Go, TS/TSX/CSS/JSON, and C++ files.

Silent (`{}`) when clean so zero context tokens are spent. When a formatter reports syntax errors,
injects at most 15 diagnostic lines via Antigravity's `injectSteps` so the agent fixes them immediately.
"""
import json
import shutil
import subprocess
import sys
from pathlib import Path

ROOT = Path(__file__).resolve().parents[2]


def run(cmd: list[str], cwd: Path) -> subprocess.CompletedProcess:
    return subprocess.run(cmd, cwd=cwd, capture_output=True, text=True, timeout=40)


def find_tool(name: str) -> str | None:
    local = ROOT / ".bin" / name
    return str(local) if local.exists() else shutil.which(name)


def main() -> None:
    try:
        raw = sys.stdin.read()
        event = json.loads(raw) if raw.strip() else {}
    except Exception:
        print(json.dumps({}))
        return

    args = (event.get("toolCall") or {}).get("args") or event.get("tool_input") or {}
    path_str = str(args.get("Path") or args.get("file_path") or "")
    if not path_str.strip():
        print(json.dumps({}))
        return

    cwd = Path(event.get("cwd") or ROOT)
    path = (Path(path_str) if Path(path_str).is_absolute() else (cwd / path_str)).resolve()
    if not path.is_file():
        print(json.dumps({}))
        return
    try:
        rel = path.relative_to(ROOT).as_posix()
    except ValueError:
        print(json.dumps({}))
        return

    problems = ""
    if rel.startswith("backend/") and rel.endswith(".go") and "/internal/store/" not in f"/{rel}":
        goimports = find_tool("goimports")
        gofmt = find_tool("gofmt")
        if goimports:
            res = run([goimports, "-w", "-local", "github.com/Shubhamf0073/previa-school-fleet", str(path)], ROOT)
        elif gofmt:
            res = run([gofmt, "-w", str(path)], ROOT)
        else:
            res = None
        if res and res.returncode != 0:
            problems = (res.stdout + res.stderr).strip()
    elif rel.startswith(("frontend/", "mobile/")) and rel.endswith((".ts", ".tsx", ".css", ".json", ".js")):
        app = ROOT / rel.split("/", 1)[0]
        biome = app / "node_modules/.bin/biome"
        if biome.exists():
            target = str(path.relative_to(app))
            res = run([str(biome), "check", "--write", "--reporter=summary", target], app)
            if res.returncode != 0:
                problems = (res.stdout + res.stderr).strip()
    elif rel.startswith("firmware/") and rel.endswith((".cpp", ".h")):
        cf = find_tool("clang-format")
        if cf and (ROOT / "firmware/.clang-format").exists():
            res = run([cf, "-i", f"--style=file:{ROOT / 'firmware/.clang-format'}", str(path)], ROOT)
            if res.returncode != 0:
                problems = (res.stdout + res.stderr).strip()

    if problems:
        lines = problems.splitlines()
        msg = "Formatter diagnostics on " + rel + ":\n" + "\n".join(lines[:15])
        if len(lines) > 15:
            msg += f"\n... ({len(lines) - 15} more lines)"
        print(json.dumps({"injectSteps": [{"systemMessage": {"systemMessage": msg}}]}, ensure_ascii=True))
        return

    print(json.dumps({}))


if __name__ == "__main__":
    main()
