#!/usr/bin/env bash
# Tests the agent guard hook without running an agent. Each case: expected exit code + JSON input.
set -uo pipefail
root="$(cd "$(dirname "$0")/.." && pwd)"
hook="$root/.claude/hooks/guard.sh"
[[ -x "$hook" ]] || { echo "hook not executable: $hook"; exit 1; }
# A synthetic pattern makes the test independent of the real (private) list.
export PGAIRLOCK_PRIVATE_PATTERNS='zz-forbidden-marker'
fail=0
run() { local want="$1" name="$2" json="$3"; printf '%s' "$json" | "$hook" >/dev/null 2>&1; local got=$?
  if [[ "$got" == "$want" ]]; then echo "ok   $name"; else echo "FAIL $name (want $want, got $got)"; fail=1; fi; }

run 0 "clean write"            "{\"tool_name\":\"Write\",\"tool_input\":{\"file_path\":\"$root/README.md\",\"content\":\"hello\"}}"
run 2 "private marker write"   "{\"tool_name\":\"Write\",\"tool_input\":{\"file_path\":\"$root/README.md\",\"content\":\"see zz-forbidden-marker\"}}"
run 2 "private marker edit"    "{\"tool_name\":\"Edit\",\"tool_input\":{\"file_path\":\"$root/x.go\",\"new_string\":\"// ZZ-FORBIDDEN-MARKER\"}}"
run 2 "private marker bash"    "{\"tool_name\":\"Bash\",\"tool_input\":{\"command\":\"git commit -m 'zz-forbidden-marker'\"}}"
run 2 "protected invariant"    "{\"tool_name\":\"Edit\",\"tool_input\":{\"file_path\":\"$root/pkg/engine/attack/atk005/invariant.go\",\"new_string\":\"x\"}}"
run 2 "protected regression"   "{\"tool_name\":\"Write\",\"tool_input\":{\"file_path\":\"$root/lab/regression/case1.sql\",\"content\":\"x\"}}"
run 2 "bash into protected"    "{\"tool_name\":\"Bash\",\"tool_input\":{\"command\":\"echo x > pkg/engine/attack/atk005/fixtures/bad.sql\"}}"
run 0 "attack implementation"  "{\"tool_name\":\"Edit\",\"tool_input\":{\"file_path\":\"$root/pkg/engine/attack/atk005/attack.go\",\"new_string\":\"x\"}}"
run 0 "outside repo"           "{\"tool_name\":\"Write\",\"tool_input\":{\"file_path\":\"/tmp/elsewhere.txt\",\"content\":\"zz-forbidden-marker\"}}"
run 0 "other tool"             "{\"tool_name\":\"Read\",\"tool_input\":{\"file_path\":\"$root/README.md\"}}"

# Registration check: the hook must be wired in .claude/settings.json for these tools.
for t in Write Edit MultiEdit Bash; do
  if jq -e --arg t "$t" '.hooks.PreToolUse[] | select(.matcher | test($t)) | .hooks[] | select(.command | test("guard.sh"))' "$root/.claude/settings.json" >/dev/null; then echo "ok   registered for $t"; else echo "FAIL not registered for $t"; fail=1; fi
done
exit $fail
