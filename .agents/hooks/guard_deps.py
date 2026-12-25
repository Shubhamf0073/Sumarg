#!/usr/bin/env python3
"""Antigravity PreToolUse(run_command): block installing or running packages not on .agents/approved-deps.txt.

Protects against AI-hallucinated package names (slopsquatting) and typosquats (`docs/07 S15`) across:
  - Go (`go get`, `go install`, `go run pkg@ver`)
  - Node (`npm`, `pnpm`, `yarn`, `bun`, `npx`, `bunx`)
  - Python (`pip`, `pip3`, `uv`, `poetry`, `pipx`)
  - Rust (`cargo add`, `cargo install`)
  - PlatformIO (`pio pkg install` / `platformio pkg install`)
"""
import json
import os
import re
import shlex
import sys
from pathlib import Path

ROOT = Path(__file__).resolve().parents[2]
APPROVED_PATH = ROOT / ".agents" / "approved-deps.txt"

SEPARATORS = {"&&", "||", ";", "|", "&"}
VALUE_FLAGS = {
    "--filter", "-F", "--dir", "-C", "--prefix", "--workspace", "--cwd",
    "-r", "--requirement", "--index-url", "-i", "--extra-index-url",
    "--target", "-t", "-e", "--environment", "-d", "--storage-dir",
}
PM_VALUE_FLAGS = {
    "npm": {"--prefix", "-w", "--workspace"},
    "pnpm": {"--filter", "-F", "--dir", "-C"},
    "yarn": {"--cwd"},
    "bun": {"--cwd"},
}
PM_BOOL_FLAGS = {
    "npm": {"-g", "--global", "-ws", "--workspaces", "-s", "--silent", "-q", "--quiet"},
    "pnpm": {"-r", "--recursive", "-w", "--workspace-root", "-g", "--global", "-s", "--silent"},
    "yarn": {"-s", "--silent"},
    "bun": {"-g", "--global"},
}
RUNNER_FLAGS = {"-y", "--yes", "--no", "-q", "--quiet", "-s", "--silent"}


def load_approved() -> dict[str, set[str]]:
    approved: dict[str, set[str]] = {"go": set(), "npm": set(), "pip": set(), "cargo": set(), "pio": set()}
    try:
        for line in APPROVED_PATH.read_text(encoding="utf-8").splitlines():
            line = line.split("#", 1)[0].strip()
            if not line:
                continue
            parts = line.split()
            if len(parts) >= 2:
                eco = "go" if parts[0] == "tool" else parts[0]
                approved.setdefault(eco, set()).add(parts[1])
    except FileNotFoundError:
        pass
    return approved


def go_ok(mod: str, approved: dict[str, set[str]]) -> bool:
    mod = mod.split("@", 1)[0]
    if mod in ("", ".", "./...", "all") or mod.startswith(("./", "../")):
        return True
    if "." not in mod.split("/", 1)[0]:
        return True
    return any(mod == a or mod.startswith(a.rstrip("/") + "/") for a in approved["go"])


def npm_name(spec: str) -> str:
    if spec.startswith("@"):
        parts = spec.split("/")
        if len(parts) < 2:
            return spec
        return f"{parts[0]}/{parts[1].split('@', 1)[0]}"
    return spec.split("@", 1)[0]


def npm_ok(spec: str, approved: dict[str, set[str]]) -> bool:
    if spec.startswith((".", "/", "file:", "link:", "workspace:")):
        return True
    if re.match(r"^(https?:|git\+|github:|git:)", spec):
        return False
    name = npm_name(spec)
    if name in approved["npm"]:
        return True
    if name.startswith("@"):
        scope = name.split("/")[0]
        return f"{scope}/*" in approved["npm"]
    return False


def pio_ok(spec: str, approved: dict[str, set[str]]) -> bool:
    base = re.split(r"[@^~<>=]", spec, 1)[0].strip()
    return base in approved["pio"]


def segments(cmd: str):
    try:
        lex = shlex.shlex(cmd, posix=True, punctuation_chars=";&|")
        lex.whitespace_split = True
        tokens = list(lex)
    except ValueError:
        tokens = cmd.split()
    seg: list[str] = []
    for t in tokens:
        if t in SEPARATORS:
            if seg:
                yield seg
            seg = []
        else:
            seg.append(t)
    if seg:
        yield seg


def positional(args: list[str]) -> list[str]:
    out, skip = [], False
    for a in args:
        if skip:
            skip = False
            continue
        if a in VALUE_FLAGS:
            skip = True
            continue
        if a.startswith("-"):
            continue
        out.append(a)
    return out


def pm_split(exe: str, args: list[str]):
    i = 0
    while i < len(args) and args[i].startswith("-"):
        flag, has_eq = args[i].split("=", 1)[0], "=" in args[i]
        if flag in PM_VALUE_FLAGS[exe]:
            i += 1 if has_eq else 2
        elif flag in PM_BOOL_FLAGS[exe] and not has_eq:
            i += 1
        else:
            return None, None
    return (args[i], args[i + 1:]) if i < len(args) else ("", [])


def pm_positional(exe: str, args: list[str]) -> list[str]:
    out, skip = [], False
    for a in args:
        if skip:
            skip = False
        elif a.startswith("-"):
            skip = a in PM_VALUE_FLAGS[exe]
        else:
            out.append(a)
    return out


def runner_packages(args: list[str]):
    pkgs, i = [], 0
    while i < len(args) and args[i].startswith("-"):
        a = args[i]
        if a == "--":
            i += 1
            break
        if a.startswith("--package="):
            pkgs.append(a.split("=", 1)[1])
        elif a in ("--package", "-p") and i + 1 < len(args):
            pkgs.append(args[i + 1])
            i += 1
        elif a not in RUNNER_FLAGS:
            return None
        i += 1
    if not pkgs and i < len(args):
        pkgs.append(args[i])
    return pkgs


def create_pkg(spec: str) -> str:
    name = npm_name(spec)
    if not name.startswith("@"):
        return "create-" + name
    if "/" not in name:
        return "@" + name[1:].split("@", 1)[0] + "/create"
    scope, rest = name.split("/", 1)
    return f"{scope}/create-{rest}"


def check(seg: list[str], approved: dict[str, set[str]]) -> list[tuple[str, str]]:
    while seg and (re.match(r"^[A-Za-z_][A-Za-z0-9_]*=", seg[0]) or seg[0] in ("env", "time", "command")):
        seg = seg[1:]
    if not seg:
        return []
    exe = os.path.basename(seg[0])
    args = seg[1:]
    bad: list[tuple[str, str]] = []

    if exe == "go" and args:
        sub = args[0]
        if sub in ("get", "install", "run") and len(args) > 1:
            for a in positional(args[1:]):
                if sub == "run" and "@" not in a:
                    continue
                if not go_ok(a, approved):
                    bad.append(("go", a))
    elif exe in ("npm", "pnpm", "yarn", "bun") and args:
        sub, rest = pm_split(exe, args)
        if sub is None:
            return [(exe, "unrecognised flag before subcommand: " + " ".join(args))]
        adds = {
            "npm": ("install", "i", "add", "in", "ins"),
            "pnpm": ("add", "install", "i"),
            "yarn": ("add",),
            "bun": ("add", "install", "i"),
        }[exe]
        runners = {
            "npm": ("exec", "x", "create", "init"),
            "pnpm": ("dlx", "create"),
            "yarn": ("dlx", "create"),
            "bun": ("x", "create"),
        }[exe]
        if sub in adds:
            for a in pm_positional(exe, rest):
                if not npm_ok(a, approved):
                    bad.append(("npm", a))
        if sub in runners:
            pkgs = [create_pkg(a) for a in pm_positional(exe, rest)[:1]] if sub in ("create", "init") else runner_packages(rest)
            if pkgs is None:
                bad.append((exe, "unrecognised flag before command: " + " ".join(rest)))
            else:
                for a in pkgs:
                    if not npm_ok(a, approved):
                        bad.append(("npm", a))
    elif exe in ("npx", "bunx") and args:
        pkgs = runner_packages(args)
        if pkgs is None:
            return [(exe, "unrecognised flag before command: " + " ".join(args))]
        for a in pkgs:
            if not npm_ok(a, approved):
                bad.append(("npm", a))
    elif exe in ("pip", "pip3", "uv", "poetry", "pipx") and args:
        if args[0] in ("install", "add") or (exe == "uv" and args[:2] == ["pip", "install"]):
            rest = args[2:] if exe == "uv" and args[0] == "pip" else args[1:]
            for a in positional(rest):
                name = re.split(r"[<>=!~\[ ]", a, 1)[0].lower()
                if name not in approved["pip"]:
                    bad.append(("pip", a))
    elif exe == "cargo" and args and args[0] in ("add", "install"):
        for a in positional(args[1:]):
            if a.split("@", 1)[0] not in approved["cargo"]:
                bad.append(("cargo", a))
    elif exe in ("pio", "platformio") and len(args) >= 2 and args[0] == "pkg" and args[1] == "install":
        i = 2
        while i < len(args):
            a = args[i]
            if a in ("-l", "--library", "-p", "--platform", "-t", "--tool") and i + 1 < len(args):
                spec = args[i + 1]
                if a in ("-l", "--library") and not pio_ok(spec, approved):
                    bad.append(("pio", spec))
                i += 2
            elif a.startswith("--library="):
                spec = a.split("=", 1)[1]
                if not pio_ok(spec, approved):
                    bad.append(("pio", spec))
                i += 1
            else:
                i += 1
    return bad


def main() -> None:
    try:
        raw = sys.stdin.read()
        event = json.loads(raw) if raw.strip() else {}
    except Exception:
        print(json.dumps({"decision": "allow"}))
        return

    args = (event.get("toolCall") or {}).get("args") or event.get("tool_input") or {}
    cmd = str(args.get("CommandLine") or args.get("command") or "")
    if not cmd.strip():
        print(json.dumps({"decision": "allow"}))
        return

    approved = load_approved()
    bad: list[tuple[str, str]] = []
    for seg in segments(cmd):
        bad.extend(check(seg, approved))

    if bad:
        listed = ", ".join(f"{eco}:{name}" for eco, name in bad)
        reason = (
            f"Blocked by .agents/hooks/guard_deps.py (docs/07 S15): not on .agents/approved-deps.txt -> {listed}. "
            "Stop and follow `/add-dependency`: present the official registry/repo URL and ask Shubham to verify "
            "and add it to `.agents/approved-deps.txt` + `docs/02 §2`."
        )
        print(json.dumps({"decision": "deny", "reason": reason}))
        return

    print(json.dumps({"decision": "allow"}))


if __name__ == "__main__":
    main()
