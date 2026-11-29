#!/usr/bin/env bash
# Tests scripts/ai-review-gate.sh with fixed inputs (no model or API calls).
set -uo pipefail
root="$(cd "$(dirname "$0")/.." && pwd)"; tmp="$(mktemp -d)"; trap 'rm -rf "$tmp"' EXIT; fail=0
H=1111111111111111111111111111111111111111
# case_ <pass|fail> <name> <file content> <gate args...>; the content is written to $tmp/in (no file when empty and "-").
case_() { local want="$1" name="$2" content="$3"; shift 3; rm -f "$tmp/in"; [[ "$content" != "-" ]] && printf '%s' "$content" > "$tmp/in"
  bash "$root/scripts/ai-review-gate.sh" "$@" >"$tmp/out" 2>&1; local got=$?
  if [[ ( $want == pass && $got == 0 ) || ( $want == fail && $got == 1 ) ]]; then echo "ok   $name"; else echo "FAIL $name (exit $got)"; cat "$tmp/out"; fail=1; fi; }
f() { printf '{"id":"f1","rule":"8","severity":"%s","file":%s,"line_start":%s,"problem":"p","scenario":"s","fix":"x"}' "$@"; }
out() { printf '{"reviewed_sha":"%s","state":"fail","findings":[%s]}' "$1" "$2"; }

# Reviewer output (author family codex or unknown).
case_ pass "valid output, no findings" "$(out $H '')" review "$tmp/in" $H
case_ pass "only a major and a nit" "$(out $H "$(f major '"a.go"' 3),$(f nit '"a.go"' 4)")" review "$tmp/in" $H
case_ pass "blocker without location is a major" "$(out $H "$(f blocker null null)")" review "$tmp/in" $H
case_ pass "blocker with file but no line is a major" "$(out $H "$(f blocker '"a.go"' null)")" review "$tmp/in" $H
case_ fail "blocker with file:line" "$(out $H "$(f blocker '"a.go"' 12)")" review "$tmp/in" $H
case_ fail "invalid JSON" '{"reviewed_sha":' review "$tmp/in" $H
case_ fail "empty output" '' review "$tmp/in" $H
case_ fail "missing output file" - review "$tmp/in" $H
case_ fail "JSON null" 'null' review "$tmp/in" $H
case_ fail "findings missing" "{\"reviewed_sha\":\"$H\",\"state\":\"pass\"}" review "$tmp/in" $H
case_ fail "unknown severity" "$(out $H "$(f critical '"a.go"' 1)")" review "$tmp/in" $H
case_ fail "reviewed another SHA" "$(out 2222222222222222222222222222222222222222 '')" review "$tmp/in" $H
case_ fail "model says pass, code sees a located blocker" "{\"reviewed_sha\":\"$H\",\"state\":\"pass\",\"findings\":[$(f blocker '"a.go"' 1)]}" review "$tmp/in" $H

# Claude-authored PR: needs a Codex Connector review on the head SHA.
cx='chatgpt-codex-connector[bot]'
case_ pass "codex review on head" "[{\"user\":{\"login\":\"$cx\"},\"commit_id\":\"$H\"}]" codex "$tmp/in" $H
case_ fail "codex review on an older SHA only" "[{\"user\":{\"login\":\"$cx\"},\"commit_id\":\"2222\"}]" codex "$tmp/in" $H
case_ fail "review on head by someone else" "[{\"user\":{\"login\":\"pgairlock-claude-b[bot]\"},\"commit_id\":\"$H\"}]" codex "$tmp/in" $H
case_ fail "no reviews" '[]' codex "$tmp/in" $H
case_ fail "reviews not JSON" 'oops' codex "$tmp/in" $H

# Evidence (merge_group, or a re-run without a model call): the latest completed ai-review run must be a success.
cr() { printf '{"name":"%s","status":"completed","conclusion":"%s","completed_at":"%s","app":{"slug":"%s"}}' "$@"; }
case_ pass "latest ai-review succeeded" "{\"check_runs\":[$(cr ai-review failure 2026-01-01T00:00:00Z github-actions),$(cr ai-review success 2026-01-02T00:00:00Z github-actions)]}" evidence "$tmp/in"
case_ fail "latest ai-review failed" "{\"check_runs\":[$(cr ai-review success 2026-01-01T00:00:00Z github-actions),$(cr ai-review failure 2026-01-02T00:00:00Z github-actions)]}" evidence "$tmp/in"
case_ fail "success from another app" "{\"check_runs\":[$(cr ai-review success 2026-01-01T00:00:00Z other-app)]}" evidence "$tmp/in"
case_ fail "no ai-review run" '{"check_runs":[]}' evidence "$tmp/in"

# Diff and author family.
case_ fail "empty diff" $'\n \n' diff "$tmp/in"
case_ pass "non-empty diff" $'diff --git a/x b/x\n+y\n' diff "$tmp/in"
fam() { local got; got="$(bash "$root/scripts/ai-review-gate.sh" family "$1" 2>/dev/null)"; if [[ "$got" == "$2" ]]; then echo "ok   family $1 = $2"; else echo "FAIL family $1: got '$got', want $2"; fail=1; fi; }
fam 'pgairlock-claude-a[bot]' claude
fam 'pgairlock-codex-b[bot]' codex
fam 'some-human' unknown
fam 'pgairlock-claude-a' unknown
fam 'evil-pgairlock-claude-a[bot]' unknown
exit $fail
