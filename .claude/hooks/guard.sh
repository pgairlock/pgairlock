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

# Only guard writes inside this repository (Bash is always checked: commit messages, heredocs, redirects).
if [[ -n "$path" && "$path" != "$root/"* && "$path" == /* ]]; then exit 0; fi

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
if [[ -n "$path" ]] && grep -E -q "$protected" <<<"$rel"; then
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
shell_protected="(lab/regression(/|$|$boundary)|$oracle($|$boundary|[|;&]))"
if [[ "$tool" == "Bash" ]] && grep -E -q "(>|>>|tee|sed -i|mv|rm|cp|git checkout|git restore)[^|;&]*($boundary|>)(\./)?$shell_protected" <<<"$shell_text"; then
  echo "Blocked by guard: shell command touches a protected gate path." >&2
  exit 2
fi
exit 0
