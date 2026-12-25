#!/usr/bin/env python3
"""Antigravity PreToolUse security & hygiene guard for read_file, edit_file, write_file, and run_command.

Enforces Sumarg's zero-exception invariants across Antigravity IDE and agy CLI:
  1. Owner HOLD & Cross-Surface single-writer lock (`.agents/handoff/STATE.json`)
  2. Zero access to secrets (.env*, db.env, *.pem, *.key, *.p8, *.p12, service-account JSONs,
     google-services.json, GoogleService-Info.plist, .cloudflared/, secrets/, .agents/local/)
  3. Token protection: blocks whole-file reads/dumps (>150 lines) of huge lockfiles and generated schemas
     (including 505 KB mobile/package-lock.json), while permitting targeted <=150-line `read_file` slices
  4. Immutability: blocks edits to sqlc output, generated OpenAPI/TS schemas, read-only reference/demo/,
     committed goose migrations, frozen hardware releases, KiCad sources, and .agents/approved-deps.txt
  5. Physical & host safety: blocks curl|sh, permission-bypass flags, eFuse burning, and board flashing
"""
import json
import re
import subprocess
import sys
from pathlib import Path

ROOT = Path(__file__).resolve().parents[2]
STATE_FILE = ROOT / ".agents" / "handoff" / "STATE.json"

SECRET_NAMES = {
    ".env",
    "db.env",
    "google-services.json",
    "googleservice-info.plist",
    "credentials.json",
    "id_rsa",
    "id_ed25519",
}
SECRET_EXTS = (".pem", ".key", ".p8", ".p12", ".pfx", ".jks", ".keystore", ".der")
GENERATED_PREFIXES = ("backend/internal/store/",)
GENERATED_FILES = {
    "frontend/src/api/schema.d.ts",
    "frontend/src/api/openapi.json",
    "mobile/src/api/schema.d.ts",
}
LOCK_FILES = {
    "frontend/package-lock.json",
    "mobile/package-lock.json",
    "backend/go.sum",
    "tools/simulator/go.sum",
}
KICAD_EXTS = (
    ".kicad_sch",
    ".kicad_pcb",
    ".kicad_pro",
    ".kicad_sym",
    ".kicad_mod",
    ".kicad_dru",
    ".kicad_jobset",
    ".kicad_wks",
)

CMD_SECRET = re.compile(
    r"(?<![\w.\-])(db\.env|\.env|\.env\.(?!example\b)[\w.\-]+|google-services\.json|GoogleService-Info\.plist|"
    r"[\w.\-]*service-account[\w.\-]*\.json)(?![\w.\-])"
    r"|[\w\-./]+\.(pem|key|p8|p12|pfx|jks|keystore)\b"
    r"|(?:/|^)\.cloudflared/"
)
CMD_DUMP = re.compile(
    r"\b(cat|less|more|bat|head|tail)\s+[^|;&]*(package-lock\.json|go\.sum|schema\.d\.ts|openapi\.json|"
    r"internal/store/\w+/models\.go|reference/demo/source/js/\S+\.js)"
)
CMD_PIPE_SHELL = re.compile(r"\b(curl|wget)\b[^|]*\|\s*(sudo\s+)?(ba|z)?sh\b")
CMD_HW_FLASH = re.compile(
    r"\b(esptool(\.py)?|espefuse(\.py)?|espsecure(\.py)?|idf\.py\s+[^|;&]*\b(flash|efuse))\b"
    r"|\bpio\s+run\b[^|;&]*(-t|--target)\s*(upload|uploadfs)\b|\bpio\s+device\s+monitor\b"
)
CMD_KICAD = re.compile(r"\.kicad_(sch|pcb|pro|sym|mod|dru|jobset|wks)\b|\b(sym|fp)-lib-table\b")
CMD_KICAD_OK = re.compile(
    r"^\s*(kicad-cli\b|bash\s+hardware/scripts/export\.sh\b|git\s+(status|diff\s+--stat|log|add|mv|rm)\b"
    r"|ls\b|find\b|du\b|wc\s+-c\b)"
)
CMD_SKIP_PERMS = re.compile(r"--dangerously-skip-permissions|--permission-mode\s+bypass")


def allow() -> None:
    print(json.dumps({"decision": "allow"}))
    sys.exit(0)


def deny(reason: str) -> None:
    print(json.dumps({"decision": "deny", "reason": reason}))
    sys.exit(0)


def detect_surface(event: dict) -> str:
    tr = str(event.get("transcriptPath") or "")
    if "antigravity-ide" in tr:
        return "ide"
    if "antigravity-cli" in tr:
        return "cli"
    return ""


def check_handoff_locks(event: dict, is_write: bool) -> None:
    if not is_write or not STATE_FILE.exists():
        return
    try:
        st = json.loads(STATE_FILE.read_text(encoding="utf-8"))
    except Exception:
        return
    if st.get("hold") is True:
        deny("Blocked: `.agents/handoff/STATE.json` has `hold: true` (owner inspection-only hold active).")
    if st.get("strict_surface_lock") is True:
        owner = st.get("active_writer_surface") or "none"
        cur = detect_surface(event)
        if cur and owner not in ("none", "", cur):
            deny(
                f"Blocked: strict surface writer lock is held by '{owner}' while this session is '{cur}'. "
                "Run `/handoff-surface` or release `active_writer_surface` in `.agents/handoff/STATE.json`."
            )


def is_secret_path(rel: str, name: str) -> bool:
    low_rel = f"/{rel.lower()}"
    low_name = name.lower()
    if low_name in SECRET_NAMES:
        return True
    if low_name.startswith(".env.") and not low_name.endswith(".example"):
        return True
    if low_name.endswith(".env") and not low_name.endswith(".env.example"):
        return True
    if low_name.endswith(SECRET_EXTS):
        return True
    if "service-account" in low_name and low_name.endswith(".json"):
        return True
    if any(seg in low_rel for seg in ("/secrets/", "/.cloudflared/", "/.agents/local/")):
        return True
    return False


def check_file_tool(event: dict, tool: str, args: dict) -> None:
    raw_path = args.get("Path") or args.get("file_path") or ""
    if not isinstance(raw_path, str) or not raw_path.strip():
        allow()

    cwd = Path(event.get("cwd") or ROOT)
    candidate = Path(raw_path) if Path(raw_path).is_absolute() else (cwd / raw_path)
    resolved = candidate.resolve()
    try:
        rel = resolved.relative_to(ROOT).as_posix()
        in_repo = True
    except ValueError:
        rel = resolved.as_posix()
        in_repo = False

    name = resolved.name

    # 1. Secrets — blocked everywhere, inside or outside the repo.
    if is_secret_path(rel, name):
        deny(
            f"Blocked: {rel} contains secrets/credentials. Check `infra/.env.example`, "
            "`infra/db.env.example`, or `infra/staging/*.example` for variable names instead."
        )

    is_write = tool in ("edit_file", "write_file", "Edit", "Write")
    if is_write and not in_repo:
        deny(f"Blocked: write target {rel} is outside the Sumarg repository root.")

    # Allow handoff state updates without triggering hold lock on the handoff folder itself.
    if is_write and not rel.startswith(".agents/handoff/"):
        check_handoff_locks(event, is_write=True)

    # 2. KiCad sources & frozen fab releases.
    if rel.startswith("hardware/") and (name.endswith(KICAD_EXTS) or name in {"sym-lib-table", "fp-lib-table"}):
        if not is_write:
            deny(
                "Blocked: KiCad sources are large S-expressions. Run `bash hardware/scripts/export.sh "
                "<board>/<project>` and inspect `out/netlist-summary.txt`, `out/pins.txt`, `out/erc*.json`, "
                "`out/drc*.json`, and `out/bom.csv`."
            )
        deny("Blocked: KiCad files are edited in KiCad by the human designer only (`hardware/README.md`).")
    if is_write and rel.startswith("hardware/") and "/release/" in rel:
        deny("Blocked: released hardware fabrication packages are frozen. Create a new revision folder.")

    # 3. Token-heavy generated & lock files on read_file (allow bounded slices <= 150 lines).
    if not is_write:
        start_ln = args.get("StartLine")
        end_ln = args.get("EndLine")
        bounded_slice = (
            isinstance(start_ln, int)
            and isinstance(end_ln, int)
            and 1 <= start_ln <= end_ln
            and (end_ln - start_ln) <= 150
        )
        if rel in LOCK_FILES and not bounded_slice:
            deny(
                f"Blocked: {rel} is a large lock/sum file. Query specific packages via `npm ls <pkg>` or "
                "`go list -m <module>`, or pass a `StartLine`..`EndLine` slice <= 150 lines."
            )
        if rel.startswith("reference/demo/source/js/") and rel.endswith(".js") and not bounded_slice:
            deny(
                "Blocked: demo JS bundles are 30–90 KB. Grep for the screen heading first and pass "
                "`StartLine`..`EndLine` (<= 150 lines) to `read_file`."
            )
        if (rel in GENERATED_FILES or (rel.startswith(GENERATED_PREFIXES) and rel.endswith("models.go"))) and not bounded_slice:
            deny(
                f"Blocked: {rel} is large generated code. Grep for the symbol first and read a <= 150-line "
                "slice, or read `backend/queries/*.sql`, `docs/schema.sql`, and Go handler structs."
            )

    # 4. Write-protected generated, reference, human-owned, and committed-migration files.
    if is_write:
        if rel in GENERATED_FILES or rel.startswith(GENERATED_PREFIXES):
            deny("Blocked: generated file. Edit `backend/queries/*.sql` or Go Huma structs, then run `make sqlc` / `make gen-api`.")
        if rel.startswith("reference/demo/"):
            deny("Blocked: `reference/demo/` is a read-only historical reference. Implement UI in `frontend/src/` or `mobile/`.")
        if rel == ".agents/approved-deps.txt":
            deny("Blocked: `.agents/approved-deps.txt` is human-edited only. Follow `/add-dependency` and ask Shubham.")
        if rel.startswith("backend/migrations/") and rel.endswith(".sql"):
            tracked = (
                subprocess.run(
                    ["git", "cat-file", "-e", f"HEAD:{rel}"], cwd=ROOT, capture_output=True
                ).returncode
                == 0
            )
            if tracked:
                deny(
                    f"Blocked: migration `{rel}` is already committed in Git. Add the next 5-digit numbered "
                    "goose migration file instead (`/db-migration`, expand/contract)."
                )


def check_command_tool(args: dict) -> None:
    cmd = str(args.get("CommandLine") or args.get("command") or "")
    if not cmd.strip():
        allow()

    if CMD_SECRET.search(cmd):
        deny(
            "Blocked: command accesses a secret/credential file. Inspect `infra/.env.example`, "
            "`infra/db.env.example`, or `infra/staging/*.example` for variable names."
        )
    if CMD_DUMP.search(cmd):
        deny(
            "Blocked: command dumps a large lockfile or generated bundle. Use `git grep -n`, `npm ls <pkg>`, "
            "or `go list -m <module>` instead."
        )
    if CMD_PIPE_SHELL.search(cmd):
        deny("Blocked: never pipe a downloaded script directly into a shell. Inspect first and ask the owner.")
    if re.search(r"\bespefuse(\.py)?\b[^|;&]*\bburn", cmd):
        deny("Blocked: eFuse burning is irreversible and runs only manually at the provisioning station.")
    if CMD_HW_FLASH.search(cmd) and not (ROOT / ".agents/local/hw_flash_allowed").exists():
        deny(
            "Blocked: flashing, eFuse, and serial-monitor commands touch physical hardware (`/hw-bringup`). "
            "The human runs them (or touches `.agents/local/hw_flash_allowed` locally, never for `espefuse burn`)."
        )
    if CMD_KICAD.search(cmd) and not all(
        CMD_KICAD_OK.match(part) for part in re.split(r"&&|\|\||;|\|", cmd) if part.strip()
    ):
        deny(
            "Blocked: KiCad sources are owned by the human hardware designer. Run "
            "`bash hardware/scripts/export.sh <board>/<project>` and inspect `out/` files."
        )
    if CMD_SKIP_PERMS.search(cmd):
        deny("Blocked: permission-bypass flags are forbidden in Sumarg.")


def main() -> None:
    try:
        raw = sys.stdin.read()
        event = json.loads(raw) if raw.strip() else {}
    except Exception:
        allow()

    tool = (event.get("toolCall") or {}).get("name") or event.get("tool_name") or ""
    args = (event.get("toolCall") or {}).get("args") or event.get("tool_input") or {}
    if not isinstance(args, dict):
        allow()

    if tool in ("read_file", "edit_file", "write_file", "Read", "Edit", "Write"):
        check_file_tool(event, tool, args)
    elif tool in ("run_command", "Bash"):
        check_command_tool(args)

    allow()


if __name__ == "__main__":
    main()
