#!/usr/bin/env bash
# Gate on local CodeQL SARIF (used while the repository cannot upload to code scanning).
# Fails unless every run has at least one invocation and every invocation succeeded, and there are zero results.
set -euo pipefail
shopt -s nullglob
files=("${1:-codeql-results}"/*.sarif)
(( ${#files[@]} > 0 )) || { echo "no SARIF files"; exit 1; }
for f in "${files[@]}"; do
  jq -e '(.runs | length) > 0' "$f" >/dev/null || { echo "$f: no runs"; exit 1; }
  jq -e 'all(.runs[]; ((.invocations // []) | length) > 0 and all(.invocations[]; .executionSuccessful == true))' "$f" >/dev/null \
    || { echo "$f: a run has no invocation or an invocation did not succeed"; exit 1; }
  jq -r '.runs[].results[]? | "\(.ruleId): \(.message.text)"' "$f"
  n=$(jq '[.runs[].results[]?] | length' "$f"); echo "$f: $n finding(s)"; (( n == 0 )) || exit 1
done
