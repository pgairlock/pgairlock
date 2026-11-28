#!/usr/bin/env bash
set -uo pipefail
root="$(cd "$(dirname "$0")/.." && pwd)"; tmp="$(mktemp -d)"; trap 'rm -rf "$tmp"' EXIT; fail=0
case_() { local want="$1" name="$2" json="$3"; rm -rf "$tmp/s"; mkdir -p "$tmp/s"; [[ -n "$json" ]] && printf '%s' "$json" > "$tmp/s/x.sarif"
  bash "$root/scripts/ci/codeql-gate.sh" "$tmp/s" >/dev/null 2>&1; local got=$?; [[ ( $want == pass && $got == 0 ) || ( $want == fail && $got != 0 ) ]] && echo "ok   $name" || { echo "FAIL $name"; fail=1; }; }
case_ pass "successful run, no results" '{"runs":[{"invocations":[{"executionSuccessful":true}],"results":[]}]}'
case_ fail "no SARIF file" ''
case_ fail "no runs" '{"runs":[]}'
case_ fail "missing invocations" '{"runs":[{"results":[]}]}'
case_ fail "empty invocations" '{"runs":[{"invocations":[],"results":[]}]}'
case_ fail "failed invocation" '{"runs":[{"invocations":[{"executionSuccessful":false}],"results":[]}]}'
case_ fail "one of two runs without invocation" '{"runs":[{"invocations":[{"executionSuccessful":true}]},{"results":[]}]}'
case_ fail "a finding" '{"runs":[{"invocations":[{"executionSuccessful":true}],"results":[{"ruleId":"go/x","message":{"text":"bad"}}]}]}'
exit $fail
