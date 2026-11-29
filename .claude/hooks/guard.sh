#!/usr/bin/env bash
# PreToolUse guard for coding agents (Claude Code hook protocol: JSON on stdin; exit 2 = block, stderr goes back to the agent).
# 1) Blocks writes containing denylisted internal references (scripts/check-private.sh --stdin).
# 2) Blocks edits to the attack oracle (invariants and fixtures) and the regression tree.
set -uo pipefail
root="$(cd "$(dirname "$0")/../.." && pwd)"
input="$(cat)"

tool="$(jq -r '.tool_name // ""' <<<"$input")"
case "$tool" in
  Write)            text="$(jq -r '.tool_input.content // ""' <<<"$input")";    path="$(jq -r '.tool_input.file_path // ""' <<<"$input")" ;;
  Edit)             text="$(jq -r '.tool_input.new_string // ""' <<<"$input")"; path="$(jq -r '.tool_input.file_path // ""' <<<"$input")" ;;
  MultiEdit)        text="$(jq -r '[.tool_input.edits[]?.new_string] | join("\n")' <<<"$input")"; path="$(jq -r '.tool_input.file_path // ""' <<<"$input")" ;;
  Bash)             text="$(jq -r '.tool_input.command // ""' <<<"$input")";    path="" ;;
  *) exit 0 ;;
esac

# Normalize file-tool paths lexically before checking scope and protected gates.
if [[ -n "$path" ]]; then
  if ! path="$(python3 - "$root" "$path" <<'PYTHON'
import os
import sys
root = os.path.normpath(sys.argv[1])
path = os.path.normpath(os.path.join(root, sys.argv[2]))
if os.path.commonpath([root.lower(), path.lower()]) != root.lower():
    sys.exit(1)
print(root + path[len(root):])
PYTHON
  )"; then
    echo "Blocked by guard: file-tool path leaves the repository." >&2
    exit 2
  fi
fi

if [[ -n "$text" ]]; then
  if ! printf '%s' "$text" | "$root/scripts/check-private.sh" --stdin; then
    echo "Blocked by guard: the change contains a denylisted internal reference. Keep repository content limited to the project itself." >&2
    exit 2
  fi
fi

# Anchor file paths after removing the repository root; nested lookalikes are editable.
attack_oracle='pkg/engine/attack/([^/]+/)*(invariant[^/]*|bad\.sql|good\.sql|doc\.md|testdata/.*)'
protected="^(lab/regression/.*|$attack_oracle)$"
rel="${path#"$root"/}"
if [[ -n "$path" ]] && grep -Ei -q "$protected" <<<"$rel"; then
  echo "Blocked by guard: $rel is a protected gate (attack oracle or regression tree). Do not change gates to make checks pass; open an issue labelled needs-human." >&2
  exit 2
fi
# Shell matching is heuristic: cd-relative writes cannot be caught.
# Strip literal absolute repo prefixes, then require a path-token boundary.
# Bare regression tree targets must match too (rm/checkout need no trailing slash).
shell_text="${text//"$root"\//}"
boundary="[[:space:]\"']"
segment="[^/[:space:]\"'|;&]+/"
oracle="pkg/engine/attack/($segment)*(invariant[^/[:space:]\"'|;&]*|bad\.sql|good\.sql|doc\.md|testdata(/[^[:space:]\"'|;&]*)?)"
# Directory operands can replace/remove the oracle without naming a protected file.
end="($|$boundary|[|;&])"
part="[^/[:space:]\"'|;&]+"
token="[^[:space:]\"'|;&]*"
directories="(lab(/regression)?/?|pkg/engine(/attack(/$part)?)?/?)"
globs="(lab/|pkg/engine/)$token[*?[]$token"
shell_protected="(lab/regression(/$token)?|$oracle|$directories|$globs)$end"
# Anchor command names, so e.g. grep rm <path> is still a read-only command.
mutation="(^|[|;&])[[:space:]]*(tee|sed[[:space:]]+-i|mv|rm|cp|git[[:space:]]+(checkout|restore))[[:space:]]"
if [[ "$tool" == "Bash" ]] && grep -Ei -q "($mutation([^|;&]*$boundary)?[\"']*|>>?$boundary*)(\\./)?$shell_protected" <<<"$shell_text"; then
  echo "Blocked by guard: shell command touches a protected gate path." >&2
  exit 2
fi
exit 0
