#!/usr/bin/env bash
# tools/agy/run.sh — Single-command Antigravity CLI (`agy`) launcher & IDE<->CLI handoff helper for Sumarg.
#
# One-word workflow commands (mirroring Antigravity IDE slash commands):
#   ./tools/agy/run.sh status     # Live milestone, gate checklist, open IDE<->CLI mailbox, and quota
#   ./tools/agy/run.sh decide     # Carbon (`exec-cpo`) runs /decide on the next open question
#   ./tools/agy/run.sh next       # Neon (`mgr-eng-lead`) runs /next single-prompt autopilot
#   ./tools/agy/run.sh break      # Carbon (`chaos-breaker`) runs /break resilience & traffic challenge
#   ./tools/agy/run.sh hack       # Carbon (`security-hacker`) runs /hack defensive AppSec audit
#   ./tools/agy/run.sh verify     # Carbon (`sec-auditor`) runs /verify 10-invariant & QA suite check
#   ./tools/agy/run.sh customer   # Carbon (`customer-india`) runs /customer Indian multi-role review
#   ./tools/agy/run.sh ship       # Neon (`mgr-eng-lead`) runs /ship gate check, plan tick, and commit
#   ./tools/agy/run.sh preflight  # Neon (`mgr-tpm-release`) runs /preflight full CI gate
#
# Direct tier/handoff launchers:
#   ./tools/agy/run.sh carbon [agent] [prompt]
#   ./tools/agy/run.sh neon   [agent] [prompt]
#   ./tools/agy/run.sh helium [agent] [prompt]
#   ./tools/agy/run.sh handoff <ide|cli> <agent> "<message>"
set -euo pipefail

ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/../.." && pwd)"
cd "$ROOT"

STATE_FILE="$ROOT/.agents/handoff/STATE.json"
MAILBOX_FILE="$ROOT/.agents/handoff/MAILBOX.md"

find_agy() {
  if command -v agy >/dev/null 2>&1; then
    command -v agy
  elif [ -x "/Applications/Antigravity.app/Contents/Resources/app/bin/agy" ]; then
    echo "/Applications/Antigravity.app/Contents/Resources/app/bin/agy"
  else
    echo ""
  fi
}

cmd="${1:-status}"
shift || true

case "$cmd" in
  status)
    echo "=== Sumarg Antigravity Workspace Status ==="
    python3 .agents/hooks/session_sync.py <<< '{"transcriptPath":"antigravity-cli","modelName":"status-check"}' \
      | python3 -c 'import json,sys; d=json.load(sys.stdin); print(d["injectSteps"][0]["systemMessage"]["systemMessage"])'
    python3 - "$STATE_FILE" <<'PY'
import json, sys
from pathlib import Path
p = Path(sys.argv[1])
if p.exists():
    st = json.loads(p.read_text(encoding="utf-8"))
    gates = st.get("gates") or {}
    g_str = ", ".join(f"{k}={v}" for k, v in gates.items())
    print(f"Carbon Gates: {g_str}")
PY
    AGY_BIN="$(find_agy)"
    if [ -n "$AGY_BIN" ]; then
      echo "=== Model Quota (agy usage) ==="
      "$AGY_BIN" usage 2>/dev/null || true
    fi
    exit 0
    ;;

  handoff)
    target_surface="${1:?usage: run.sh handoff <ide|cli> <agent> <message>}"
    target_agent="${2:?usage: run.sh handoff <ide|cli> <agent> <message>}"
    shift 2
    msg="${*:?message required}"
    today="$(date -u +%Y-%m-%d)"
    now_utc="$(date -u +%Y-%m-%dT%H:%M:%SZ)"
    target_upper="$(printf '%s' "$target_surface" | tr '[:lower:]' '[:upper:]')"
    cat >> "$MAILBOX_FILE" <<EOF

### [OPEN] $today — Handoff to $target_upper (@$target_agent)
- **FROM**: \`cli\` (\`$now_utc\`)
- **FOR**: \`${target_surface}\` (\`@$target_agent\`)
- **ACTION**: $msg
EOF
    python3 - "$STATE_FILE" "$target_surface" "$target_agent" "$msg" "$now_utc" <<'PY'
import json, sys
from pathlib import Path
p = Path(sys.argv[1])
st = json.loads(p.read_text(encoding="utf-8")) if p.exists() else {}
st["active_writer_surface"] = "none"
st["last_updated_utc"] = sys.argv[5]
st["recommended_next"] = {
    "surface": sys.argv[2],
    "agent": sys.argv[3],
    "prompt": sys.argv[4],
}
p.write_text(json.dumps(st, indent=2) + "\n", encoding="utf-8")
PY
    echo "Recorded [OPEN] handoff ticket for ${target_surface} (@${target_agent}) in .agents/handoff/MAILBOX.md"
    exit 0
    ;;

  decide)
    MODEL="gemini-4-carbon"; EFFORT="high"; AGENT="exec-cpo"
    PROMPT="/decide${*:+ $*}"
    ;;

  next|lead)
    MODEL="gemini-4-neon"; EFFORT="high"; AGENT="mgr-eng-lead"
    PROMPT="/next${*:+ $*}"
    ;;

  break)
    MODEL="gemini-4-carbon"; EFFORT="high"; AGENT="chaos-breaker"
    PROMPT="/break${*:+ $*}"
    ;;

  hack)
    MODEL="gemini-4-carbon"; EFFORT="high"; AGENT="security-hacker"
    PROMPT="/hack${*:+ $*}"
    ;;

  verify)
    MODEL="gemini-4-carbon"; EFFORT="high"; AGENT="sec-auditor"
    PROMPT="/verify${*:+ $*}"
    ;;

  customer)
    MODEL="gemini-4-carbon"; EFFORT="high"; AGENT="customer-india"
    PROMPT="/customer${*:+ $*}"
    ;;

  ship)
    MODEL="gemini-4-neon"; EFFORT="high"; AGENT="mgr-eng-lead"
    PROMPT="/ship${*:+ $*}"
    ;;

  preflight)
    MODEL="gemini-4-neon"; EFFORT="high"; AGENT="mgr-tpm-release"
    PROMPT="/preflight${*:+ $*}"
    ;;

  carbon)
    MODEL="gemini-4-carbon"; EFFORT="high"; AGENT="${1:-exec-cpo}"
    shift || true; PROMPT="${*:-}"
    ;;

  neon)
    MODEL="gemini-4-neon"; EFFORT="high"; AGENT="${1:-sr-backend-go}"
    shift || true; PROMPT="${*:-}"
    ;;

  helium)
    MODEL="gemini-helium"; EFFORT="medium"; AGENT="${1:-jr-test-sim}"
    shift || true; PROMPT="${*:-}"
    ;;

  *)
    echo "Unknown command '$cmd'. Expected: status | decide | next | break | hack | verify | customer | ship | preflight | carbon | neon | helium | handoff" >&2
    exit 1
    ;;
esac

AGY_BIN="$(find_agy)"
if [ -z "$AGY_BIN" ]; then
  echo "agy CLI binary not found on PATH. Install Antigravity CLI or add agy to PATH, then run:" >&2
  echo "  SUMARG_AGENT_ROLE=$AGENT agy --model $MODEL --effort $EFFORT --agent $AGENT --sandbox ${PROMPT:+-p \"$PROMPT\"}" >&2
  exit 127
fi

export SUMARG_AGENT_ROLE="$AGENT"
if [ -n "$PROMPT" ]; then
  exec "$AGY_BIN" --model "$MODEL" --effort "$EFFORT" --agent "$AGENT" --sandbox -p "$PROMPT"
else
  exec "$AGY_BIN" --model "$MODEL" --effort "$EFFORT" --agent "$AGENT" --sandbox
fi
