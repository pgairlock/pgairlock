#!/usr/bin/env bash
# Tests agent and Git hook refusals without running an agent or using the network.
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
run 2 "attack implementation"  "{\"tool_name\":\"Edit\",\"tool_input\":{\"file_path\":\"$root/pkg/engine/attack/atk005/attack.go\",\"new_string\":\"x\"}}"
run 0 "outside repo"           "{\"tool_name\":\"Write\",\"tool_input\":{\"file_path\":\"/tmp/elsewhere.txt\",\"content\":\"zz-forbidden-marker\"}}"
run 0 "other tool"             "{\"tool_name\":\"Read\",\"tool_input\":{\"file_path\":\"$root/README.md\"}}"

# These paths are only hook inputs: never modify the protected trees themselves.
for tree in pkg/engine/attack lab/regression; do
  for path in "$tree/nested/deep/check.go" "$tree/new-file.go" "$tree/notes.txt"; do
    for tool in Write Edit MultiEdit; do
      json="$(jq -nc --arg tool "$tool" --arg path "$root/$path" \
        '{tool_name:$tool,tool_input:{file_path:$path,content:"x",new_string:"x",edits:[{new_string:"x"}]}}')"
      run 2 "$tool protects $path" "$json"
    done
    json="$(jq -nc --arg command "echo x > $path" '{tool_name:"Bash",tool_input:{command:$command}}')"
    run 2 "Bash protects $path" "$json"
  done
done
run 0 "unprotected engine file" '{"tool_name":"Edit","tool_input":{"file_path":"pkg/engine/probe/probe.go","new_string":"x"}}'

# Isolate Git state and patterns, including when invoked from an actual Git hook.
(
  set -e
  unset GIT_DIR GIT_WORK_TREE GIT_INDEX_FILE GIT_COMMON_DIR
  tmp="$(mktemp -d)"
  trap 'rm -rf "$tmp"' EXIT
  unset PGAIRLOCK_PRIVATE_PATTERNS
  export PGAIRLOCK_PRIVATE_PATTERNS_FILE="$tmp/patterns.txt"
  export PGAIRLOCK_PRIVATE_OPTIONAL=0
  printf '%s\n' 'zz-test-commit-denied' > "$PGAIRLOCK_PRIVATE_PATTERNS_FILE"
  mkdir -p "$tmp/repo/scripts"
  cp "$root/scripts/check-private.sh" "$tmp/repo/scripts/"
  cd "$tmp/repo"
  git init -q
  git config user.name 'Hook Test'
  git config user.email 'hook-test@example.invalid'
  git config commit.gpgsign false
  git config core.hooksPath "$root/.githooks"
  printf '%s\n' 'zz-test-commit-denied' > blocked.txt
  git add blocked.txt
  if git commit -m 'test: denied reference' > "$tmp/output" 2>&1; then
    echo "FAIL pre-commit accepted denylisted reference"; exit 1
  fi
  # A scanner/setup failure is not evidence that the private-reference gate worked.
  if ! grep -Fq 'private-check: denylisted reference in: blocked.txt' "$tmp/output"; then
    echo "FAIL pre-commit refused for an unexpected reason"; cat "$tmp/output"; exit 1
  fi
  if git rev-parse --verify HEAD >/dev/null 2>&1; then
    echo "FAIL refused commit created HEAD"; exit 1
  fi
  echo "ok   pre-commit blocks denylisted reference"
  printf '%s\n' 'not a conventional message' > "$tmp/message"
  if bash "$root/.githooks/commit-msg" "$tmp/message" > "$tmp/output" 2>&1; then
    echo "FAIL commit-msg accepted non-Conventional message"; exit 1
  fi
  grep -Fq 'commit-msg: use Conventional Commits' "$tmp/output"
  echo "ok   commit-msg refuses non-Conventional message"
  printf '%s\n' 'test(harness): accept conventional message' > "$tmp/message"
  bash "$root/.githooks/commit-msg" "$tmp/message"
  echo "ok   commit-msg accepts Conventional message"
)
git_tests_status=$?
if (( git_tests_status != 0 )); then echo "FAIL Git hook tests (exit $git_tests_status)"; fail=1; fi

# Registration check: the hook must be wired in .claude/settings.json for these tools.
for t in Write Edit MultiEdit Bash; do
  if jq -e --arg t "$t" '.hooks.PreToolUse[] | select(.matcher | test($t)) | .hooks[] | select(.command | test("guard.sh"))' "$root/.claude/settings.json" >/dev/null; then echo "ok   registered for $t"; else echo "FAIL not registered for $t"; fail=1; fi
done
exit $fail
