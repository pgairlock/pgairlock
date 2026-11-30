#!/usr/bin/env bash
# Tests scripts/ai-review-gate.sh with fixed inputs (no model or API calls).
set -uo pipefail
root="$(cd "$(dirname "$0")/.." && pwd)"; tmp="$(mktemp -d)"; trap 'rm -rf "$tmp"' EXIT; fail=0
H=1111111111111111111111111111111111111111
wf="$root/.github/workflows/ai-review.yml"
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
# Schema: every required field present (null allowed where the schema allows it), no unknown property.
g() { printf '{"id":"f1","rule":"8","severity":"blocker",%s"problem":"p","scenario":"s","fix":"x"}' "$1"; }
case_ fail "blocker without the file field" "$(out $H "$(g '"line_start":3,')")" review "$tmp/in" $H
case_ fail "blocker without the line_start field" "$(out $H "$(g '"file":"a.go",')")" review "$tmp/in" $H
case_ fail "blocker without file and line_start fields" "$(out $H "$(g '')")" review "$tmp/in" $H
case_ fail "finding without a fix" "$(out $H '{"id":"f1","rule":"8","severity":"major","file":null,"line_start":null,"problem":"p","scenario":"s"}')" review "$tmp/in" $H
case_ fail "state missing" "{\"reviewed_sha\":\"$H\",\"findings\":[]}" review "$tmp/in" $H
case_ fail "unknown top-level property" "{\"reviewed_sha\":\"$H\",\"state\":\"pass\",\"findings\":[],\"verdict\":\"approve\"}" review "$tmp/in" $H
case_ fail "unknown finding property" "$(out $H '{"id":"f1","rule":"8","severity":"major","file":null,"line_start":null,"problem":"p","scenario":"s","fix":"x","waived":true}')" review "$tmp/in" $H
case_ fail "line_start below 1" "$(out $H "$(f major '"a.go"' 0)")" review "$tmp/in" $H
mkdir -p "$tmp/noschema/scripts"; cp "$root/scripts/ai-review-gate.sh" "$tmp/noschema/scripts/"
printf '%s' "$(out $H '')" > "$tmp/valid.json"
if bash "$tmp/noschema/scripts/ai-review-gate.sh" review "$tmp/valid.json" $H >/dev/null 2>&1; then echo "FAIL schema file missing passes"; fail=1; else echo "ok   schema file missing"; fi

# Claude-authored PR: the latest Codex Connector review on the head SHA must be APPROVED, or COMMENTED without P0/P1.
cx='chatgpt-codex-connector[bot]'
rv() { printf '{"id":%s,"user":{"login":"%s"},"commit_id":"%s","state":"%s","body":"%s"}' "$@"; }
p1='![P1 Badge](https://img.shields.io/badge/P1-orange?style=flat) stale proof accepted'
ok='Codex Review: no major issues found.'
p0c='![P0 Badge](https://img.shields.io/badge/P0-red) data loss'
case_ pass "codex approved on head with a body" "[$(rv 1 "$cx" $H APPROVED "$ok")]" codex "$tmp/in" $H
case_ pass "codex commented without P0/P1" "[$(rv 1 "$cx" $H COMMENTED 'Suggestions. ![P2 Badge](https://img.shields.io/badge/P2-yellow)')]" codex "$tmp/in" $H
case_ fail "codex approved with an empty body" "[$(rv 1 "$cx" $H APPROVED '')]" codex "$tmp/in" $H
case_ fail "codex commented with a blank body" "[$(rv 1 "$cx" $H COMMENTED '  ')]" codex "$tmp/in" $H
case_ fail "codex review without a body field" "[{\"id\":1,\"user\":{\"login\":\"$cx\"},\"commit_id\":\"$H\",\"state\":\"COMMENTED\"}]" codex "$tmp/in" $H
case_ fail "codex could not complete the review" "[$(rv 1 "$cx" $H COMMENTED 'Codex could not complete this review. Try again later.')]" codex "$tmp/in" $H
case_ fail "codex hit an error" "[$(rv 1 "$cx" $H COMMENTED 'Something went wrong while reviewing.')]" codex "$tmp/in" $H
case_ fail "codex approved with a P0 inline comment" "[$(rv 1 "$cx" $H APPROVED "$ok\\n$p0c")]" codex "$tmp/in" $H
case_ fail "codex commented with a P1" "[$(rv 1 "$cx" $H COMMENTED "$p1")]" codex "$tmp/in" $H
case_ fail "codex commented with a P0" "[$(rv 1 "$cx" $H COMMENTED "$p0c")]" codex "$tmp/in" $H
case_ fail "codex requested changes" "[$(rv 1 "$cx" $H CHANGES_REQUESTED "$ok")]" codex "$tmp/in" $H
case_ fail "codex review dismissed" "[$(rv 1 "$cx" $H DISMISSED "$ok")]" codex "$tmp/in" $H
case_ fail "codex review without a state" "[{\"id\":1,\"user\":{\"login\":\"$cx\"},\"commit_id\":\"$H\",\"body\":\"$ok\"}]" codex "$tmp/in" $H
case_ fail "codex review with an unknown state" "[$(rv 1 "$cx" $H PENDING "$ok")]" codex "$tmp/in" $H
case_ fail "latest codex review has a P1, older approved" "[$(rv 1 "$cx" $H APPROVED "$ok"),$(rv 2 "$cx" $H COMMENTED "$p1")]" codex "$tmp/in" $H
case_ fail "older codex review on head has a P1, latest clean" "[$(rv 1 "$cx" $H COMMENTED "$p1"),$(rv 2 "$cx" $H APPROVED "$ok")]" codex "$tmp/in" $H
case_ pass "P1 on an older SHA, clean review on head" "[$(rv 1 "$cx" 2222 COMMENTED "$p1"),$(rv 2 "$cx" $H APPROVED "$ok")]" codex "$tmp/in" $H
case_ fail "codex review on an older SHA only" "[$(rv 1 "$cx" 2222 APPROVED '')]" codex "$tmp/in" $H
case_ fail "approval on head by someone else" "[$(rv 1 'pgairlock-claude-b[bot]' $H APPROVED "$ok")]" codex "$tmp/in" $H
case_ fail "no reviews" '[]' codex "$tmp/in" $H
case_ fail "reviews not JSON" 'oops' codex "$tmp/in" $H

# Claude-authored PR, no-findings path: Codex posts no review, only an issue comment with a codex-review-state line;
# the latest such comment from the connector must say completed, no unresolved findings, for the head SHA.
st() { jq -cn --arg sha "$1" --arg st "$2" --argjson u "$3" '{code_review: {commit_sha: $sha, has_any_findings: $u,
  has_unresolved_findings: $u, status: $st}, security_review: {commit_sha: null, has_any_findings: null, has_unresolved_findings: null, status: null}}'; }
ic() { jq -cn --argjson id "$1" --arg u "$2" --arg t "$3" --arg b "$4" '{id: $id, user: {login: $u}, updated_at: $t, body: $b}'; }
sb() { printf '<!-- codex-review-state:v1 %s -->\n\n<details>\n<summary><strong>Codex Review Summary</strong>: Completed</summary>\n</details>' "$1"; }
receipt=$'<!-- codex-review-receipt:v1 -->\n\nCodex Review: Didn\'t find any major issues. Another round soon, please!\n\n**Reviewed commit:** `1111111111`'
# cc <pass|fail> <name> <reviews json> <issue comments json>
cc() { printf '%s' "$4" > "$tmp/ic"; case_ "$1" "$2" "$3" codex "$tmp/in" $H "$tmp/ic"; }
good="$(ic 1 "$cx" 2026-11-29T09:55:37Z "$(sb "$(st $H completed false)")")"
cc pass "state comment: completed, no unresolved findings" '[]' "[$good]"
cc pass "state comment updated after a later receipt comment" '[]' "[$good,$(ic 2 "$cx" 2026-11-29T09:55:35Z "$receipt")]"
cc pass "review path still passes with no state comment" "[$(rv 1 "$cx" $H APPROVED "$ok")]" '[]'
cc fail "state comment for another SHA" '[]' "[$(ic 1 "$cx" 2026-11-29T09:55:37Z "$(sb "$(st 2222 completed false)")")]"
if grep -q "waiting for Codex review on $H" "$tmp/out"; then echo "ok   another SHA still asks for a review of the head"; else echo "FAIL another SHA message"; cat "$tmp/out"; fail=1; fi
cc fail "latest state comment for another SHA, older for head" '[]' "[$good,$(ic 2 "$cx" 2026-11-29T10:10:00Z "$(sb "$(st 2222 completed false)")")]"
cc fail "state comment still in progress" '[]' "[$(ic 1 "$cx" 2026-11-29T09:55:37Z "$(sb "$(st $H in_progress false)")")]"
cc fail "state comment with unresolved findings" '[]' "[$(ic 1 "$cx" 2026-11-29T09:55:37Z "$(sb "$(st $H completed true)")")]"
cc fail "state comment without has_unresolved_findings" '[]' "[$(ic 1 "$cx" 2026-11-29T09:55:37Z "$(sb "{\"code_review\":{\"commit_sha\":\"$H\",\"status\":\"completed\"}}")")]"
cc fail "state comment with malformed JSON" '[]' "[$(ic 1 "$cx" 2026-11-29T09:55:37Z "$(sb "{\"code_review\":{\"commit_sha\":\"$H\",")")]"
cc fail "state comment from someone else" '[]' "[$(ic 1 'pgairlock-claude-b[bot]' 2026-11-29T09:55:37Z "$(sb "$(st $H completed false)")")]"
cc fail "receipt comment only" '[]' "[$(ic 2 "$cx" 2026-11-29T09:55:35Z "$receipt")]"
cc fail "state completed but a P1 review on head" "[$(rv 1 "$cx" $H COMMENTED "$p1")]" "[$good]"
cc fail "state completed but an approved review with a P0 inline comment" "[$(rv 1 "$cx" $H APPROVED "$ok\\n$p0c")]" "[$good]"
cc fail "no reviews and no comments" '[]' '[]'
cc fail "issue comments not JSON" '[]' 'oops'
# Review and state comment both present for the head: the newer signal decides (P0/P1 still fails first).
rt() { printf '{"id":%s,"user":{"login":"%s"},"commit_id":"%s","state":"%s","body":"%s","submitted_at":"%s"}' "$@"; }
gs() { ic 1 "$cx" "$1" "$(sb "$(st $H "$2" "$3")")"; }
T1=2026-11-29T10:00:00Z; T2=2026-11-29T11:00:00Z
cc fail "newer empty review overrides an older passing state" "[$(rt 1 "$cx" $H APPROVED '' $T2)]" "[$(gs $T1 completed false)]"
cc fail "newer incomplete review overrides an older passing state" "[$(rt 1 "$cx" $H COMMENTED 'Codex could not complete this review.' $T2)]" "[$(gs $T1 completed false)]"
cc fail "newer dismissed review overrides an older passing state" "[$(rt 1 "$cx" $H DISMISSED "$ok" $T2)]" "[$(gs $T1 completed false)]"
cc pass "newer passing state overrides an older incomplete review" "[$(rt 1 "$cx" $H COMMENTED 'Codex could not complete this review.' $T1)]" "[$(gs $T2 completed false)]"
cc pass "newer passing review overrides an older in-progress state" "[$(rt 1 "$cx" $H APPROVED "$ok" $T2)]" "[$(gs $T1 in_progress false)]"
cc fail "newer state with unresolved findings overrides an older passing review" "[$(rt 1 "$cx" $H APPROVED "$ok" $T1)]" "[$(gs $T2 completed true)]"
cc pass "both signals pass" "[$(rt 1 "$cx" $H APPROVED "$ok" $T1)]" "[$(gs $T2 completed false)]"
cc fail "same time, review fails and state passes" "[$(rt 1 "$cx" $H APPROVED '' $T1)]" "[$(gs $T1 completed false)]"
cc fail "failing review without a time and a passing state" "[$(rv 1 "$cx" $H APPROVED '')]" "[$(gs $T2 completed false)]"
cc fail "newer passing state does not hide a P1 in an older review" "[$(rt 1 "$cx" $H COMMENTED "$p1" $T1)]" "[$(gs $T2 completed false)]"
# Completed state with unresolved findings: only P0/P1 blocks (W9). Findings are the inline comments (.inline) of all
# Codex reviews of the PR, on any commit (Codex carries unresolved threads across pushes); an unresolved finding without
# a P badge has unknown severity and fails.
ri() { jq -cn --argjson id "$1" --arg u "$cx" --arg sha "$2" --arg b "$3" --argjson in "$4" --arg t "$T1" \
  '{id: $id, user: {login: $u}, commit_id: $sha, state: "COMMENTED", submitted_at: $t, body: ([$b] + $in | join("\n")), inline: $in}'; }
p2i='**<sub><sub>![P2 Badge](https://img.shields.io/badge/P2-yellow?style=flat)</sub></sub>  Bound the startup sweep**'
p3i='![P3 Badge](https://img.shields.io/badge/P3-green?style=flat) naming'
p1i='**<sub><sub>![P1 Badge](https://img.shields.io/badge/P1-orange?style=flat)</sub></sub>  Stale proof accepted**'
unres="$(gs $T2 completed true)"
cc pass "unresolved P2-only findings pass" "[$(ri 1 $H 'Codex Review: suggestions' "$(jq -cn --arg a "$p2i" '[$a]')")]" "[$unres]"
cc pass "unresolved P2 and P3 findings pass" "[$(ri 1 $H 'Codex Review: suggestions' "$(jq -cn --arg a "$p2i" --arg b "$p3i" '[$a, $b]')")]" "[$unres]"
cc fail "unresolved P1 finding fails" "[$(ri 1 $H 'Codex Review: suggestions' "$(jq -cn --arg a "$p1i" '[$a]')")]" "[$unres]"
cc fail "unresolved P2 and P1 findings fail" "[$(ri 1 $H 'Codex Review: suggestions' "$(jq -cn --arg a "$p2i" --arg b "$p1i" '[$a, $b]')")]" "[$unres]"
cc fail "P1 only in .inline, not in the body" "[$(jq -cn --arg u "$cx" --arg a "$p1i" '{id: 1, user: {login: $u}, commit_id: "'$H'", state: "COMMENTED", submitted_at: "2026-11-29T10:00:00Z", body: "Codex Review: suggestions", inline: [$a]}')]" "[$unres]"
cc fail "unresolved finding without a badge fails" "[$(ri 1 $H 'Codex Review: suggestions' '["Consider bounding the sweep"]')]" "[$unres]"
cc fail "unresolved P2 and an unbadged finding fail" "[$(ri 1 $H 'Codex Review: suggestions' "$(jq -cn --arg a "$p2i" '[$a, "Consider X"]')")]" "[$unres]"
cc fail "unresolved findings but no inline comment on the PR" "[$(ri 1 $H 'Codex Review: suggestions' '[]'),$(ri 2 2222 'Codex Review: suggestions' '[]')]" "[$unres]"
cc pass "unresolved P2 carried from an older commit (head is a merge commit)" "[$(ri 1 2222 'Codex Review: suggestions' "$(jq -cn --arg a "$p2i" '[$a]')")]" "[$unres]"
cc fail "unresolved P1 on an older commit still blocks" "[$(ri 1 2222 'Codex Review: suggestions' "$(jq -cn --arg a "$p1i" '[$a]')")]" "[$unres]"
cc fail "P2 on the head, P1 on an older commit" "[$(ri 1 2222 'Codex Review: suggestions' "$(jq -cn --arg a "$p1i" '[$a]')"),$(ri 2 $H 'Codex Review: suggestions' "$(jq -cn --arg a "$p2i" '[$a]')")]" "[$unres]"
cc fail "unbadged finding on an older commit" "[$(ri 1 2222 'Codex Review: suggestions' '["Consider X"]'),$(ri 2 $H 'Codex Review: suggestions' "$(jq -cn --arg a "$p2i" '[$a]')")]" "[$unres]"
cc pass "inline comments of a non-Codex review are not Codex findings" "[$(ri 1 2222 'Codex Review: suggestions' "$(jq -cn --arg a "$p2i" '[$a]')"),$(jq -cn '{id: 3, user: {login: "some-human"}, commit_id: "2222", state: "COMMENTED", body: "nit", inline: ["Consider X"]}')]" "[$unres]"
cc fail "unresolved P2 findings but the state is not completed" "[$(ri 1 $H 'Codex Review: suggestions' "$(jq -cn --arg a "$p2i" '[$a]')")]" "[$(gs $T2 in_progress true)]"

# Evidence (merge_group, or a review event without a model call): the LATEST ai-review check run for the SHA,
# from a run of .github/workflows/ai-review.yml on a pull_request event for that SHA, must have succeeded.
# cr <id> <suite> <status> <conclusion> [app] [name]; wr <run id> <suite> [workflow name] [path] [event] [sha]
cr() { printf '{"id":%s,"name":"%s","head_sha":"%s","status":"%s","conclusion":%s,"app":{"slug":"%s"},"check_suite":{"id":%s}}' \
  "$1" "${6:-ai-review}" $H "$3" "$4" "${5:-github-actions}" "$2"; }
wr() { printf '{"id":%s,"check_suite_id":%s,"name":"%s","path":"%s","event":"%s","head_sha":"%s"}' \
  "$1" "$2" "${3:-ai-review}" "${4:-.github/workflows/ai-review.yml}" "${5:-pull_request}" "${6:-$H}"; }
ev() { printf '{"check_runs":[%s],"workflow_runs":[%s]}' "$1" "$2"; }
case_ pass "latest ai-review succeeded" "$(ev "$(cr 10 100 completed '"failure"'),$(cr 11 101 completed '"success"')" "$(wr 1 100),$(wr 2 101)")" evidence "$tmp/in" $H
case_ pass "success from a pull_request_review run" "$(ev "$(cr 11 101 completed '"success"')" "$(wr 2 101 ai-review .github/workflows/ai-review.yml pull_request_review)")" evidence "$tmp/in" $H
case_ pass "the current run is ignored" "$(ev "$(cr 11 101 completed '"success"'),$(cr 12 102 in_progress null)" "$(wr 2 101),$(wr 3 102)")" evidence "$tmp/in" $H 3
case_ fail "latest ai-review failed, older succeeded" "$(ev "$(cr 10 100 completed '"success"'),$(cr 11 101 completed '"failure"')" "$(wr 1 100),$(wr 2 101)")" evidence "$tmp/in" $H
case_ fail "latest ai-review pending, older succeeded" "$(ev "$(cr 10 100 completed '"success"'),$(cr 11 101 in_progress null)" "$(wr 1 100),$(wr 2 101)")" evidence "$tmp/in" $H
case_ fail "same-name success from another workflow" "$(ev "$(cr 11 101 completed '"success"')" "$(wr 2 101 sneaky .github/workflows/sneaky.yml)")" evidence "$tmp/in" $H
case_ fail "same workflow name at another path" "$(ev "$(cr 11 101 completed '"success"')" "$(wr 2 101 ai-review .github/workflows/other.yml)")" evidence "$tmp/in" $H
case_ fail "newer success from another workflow hides a failure" "$(ev "$(cr 10 100 completed '"failure"'),$(cr 11 101 completed '"success"')" "$(wr 1 100),$(wr 2 101 sneaky .github/workflows/sneaky.yml)")" evidence "$tmp/in" $H
case_ fail "success from a run on another event" "$(ev "$(cr 11 101 completed '"success"')" "$(wr 2 101 ai-review .github/workflows/ai-review.yml merge_group)")" evidence "$tmp/in" $H
case_ fail "success from a run for another SHA" "$(ev "$(cr 11 101 completed '"success"')" "$(wr 2 101 ai-review .github/workflows/ai-review.yml pull_request 2222)")" evidence "$tmp/in" $H
case_ fail "check run without a workflow run" "$(ev "$(cr 11 101 completed '"success"')" '')" evidence "$tmp/in" $H
case_ fail "success from another app" "$(ev "$(cr 11 101 completed '"success"' other-app)" "$(wr 2 101)")" evidence "$tmp/in" $H
case_ fail "no ai-review run" '{"check_runs":[],"workflow_runs":[]}' evidence "$tmp/in" $H
case_ fail "evidence not JSON" 'oops' evidence "$tmp/in" $H

# Resolved threads count only when a listed maintainer resolved them (#107).
th() { printf '[{"data":{"repository":{"pullRequest":{"reviewThreads":{"nodes":[%s]}}}}}]' "$1"; }
tn() { printf '{"isResolved":%s,"resolvedBy":%s,"comments":{"nodes":[{"databaseId":%s}]}}' "$@"; }
res() { local got; printf '%s' "$2" > "$tmp/th"; got="$(bash "$root/scripts/ai-review-gate.sh" resolved "$tmp/th" "$3" 2>/dev/null)"
  if [[ "$got" == "$4" ]]; then echo "ok   resolved: $1"; else echo "FAIL resolved: $1: got '$got', want $4"; fail=1; fi; }
res "maintainer-resolved thread" "$(th "$(tn true '{"login":"boss"}' 5)")" boss '[5]'
res "bot-resolved thread is ignored" "$(th "$(tn true '{"login":"pgairlock-claude-a[bot]"}' 5)")" boss '[]'
res "unresolved thread is ignored" "$(th "$(tn false null 5)")" boss '[]'
res "empty resolver list trusts nobody" "$(th "$(tn true '{"login":"boss"}' 5)")" '' '[]'
res "resolver list with spaces" "$(th "$(tn true '{"login":"boss"}' 5),$(tn true '{"login":"x"}' 6)")" ' x , boss' '[5,6]'
res "resolvedBy missing" "$(th "$(tn true null 5)")" boss '[]'
case_ fail "threads not JSON" 'oops' resolved "$tmp/in" boss

# Merge queue (W6/W7): no model call; every PR in the group needs ai-review evidence for its current head SHA.
# A group is a linear chain of squash commits base -> m1 [-> m2]; each commit is the tip of one gh-readonly-queue ref.
B=bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb; M1=cccccccccccccccccccccccccccccccccccccccc; M2=dddddddddddddddddddddddddddddddddddddddd
H2=2222222222222222222222222222222222222222
qref() { printf 'refs/heads/gh-readonly-queue/main/pr-%s-%s' "$1" "$2"; }
# grp <head sha> <head_ref> <commits json> <refs json> <pulls json> <evidence json>
grp() { fixture jq -cn --arg h "$1" --arg hr "$2" --arg b $B --argjson c "$3" --argjson r "$4" --argjson p "$5" --argjson e "$6" \
  '{event: {head_sha: $h, base_sha: $b, head_ref: $hr, base_ref: "refs/heads/main"},
    compare: {status: "ahead", behind_by: 0, total_commits: ($c | length), commits: $c}, refs: $r, pulls: $p, evidence: $e}'; }
cm() { printf '{"sha":"%s","parents":[{"sha":"%s"}]}' "$1" "$2"; }
rf() { printf '{"ref":"%s","object":{"sha":"%s","type":"commit"}}' "$(qref "$1" "$2")" "$3"; }
# evidence for PR head $1: one check run with conclusion $2 from a trusted pull_request run
evd() { printf '{"check_runs":[{"id":11,"name":"ai-review","head_sha":"%s","status":"completed","conclusion":%s,"app":{"slug":"github-actions"},"check_suite":{"id":101}}],"workflow_runs":[%s]}' \
  "$1" "$2" "$(wr 2 101 ai-review .github/workflows/ai-review.yml pull_request "$1")"; }
# evm <pr> <evidence json> ...: evidence map keyed by PR number (built by jq: bash 3.2 brace-expands "{a},{b}" in $(...)).
# No _nwise: it is a jq-internal helper that jq 1.8 removed. A fixture that fails to build marks the run as failed, so a
# fail case cannot pass on an empty input.
fixture() { "$@" || { echo "FAIL fixture: $*" >&2; touch "$tmp/fixture-error"; }; }
evm() { fixture jq -cn '$ARGS.positional as $a | [range(0; $a | length; 2) | {key: $a[.], value: ($a[. + 1] | fromjson)}] | from_entries' --args "$@"; }
pls() { fixture jq -cn '$ARGS.positional as $a | [range(0; $a | length; 3)
  | {key: $a[.], value: {number: ($a[.] | tonumber), state: $a[. + 2], base: {ref: "main"}, head: {sha: $a[. + 1]}}}] | from_entries' --args "$@"; }
e7="$(evd $H '"success"')"; e7red="$(evd $H '"failure"')"; e9="$(evd $H2 '"success"')"
one_c="[$(cm $M1 $B)]"; one_r="[$(rf 7 $B $M1)]"; one_p="$(pls 7 $H open)"
case_ pass "merge group: one PR with green evidence" "$(grp $M1 "$(qref 7 $B)" "$one_c" "$one_r" "$one_p" "$(evm 7 "$e7")")" merge-group "$tmp/in"
case_ fail "merge group: missing evidence" "$(grp $M1 "$(qref 7 $B)" "$one_c" "$one_r" "$one_p" '{}')" merge-group "$tmp/in"
case_ fail "merge group: no ai-review run for the head" "$(grp $M1 "$(qref 7 $B)" "$one_c" "$one_r" "$one_p" '{"7":{"check_runs":[],"workflow_runs":[]}}')" merge-group "$tmp/in"
red="$(jq -c --arg h $H '.check_runs += [{id: 12, name: "ai-review", head_sha: $h, status: "completed", conclusion: "failure", app: {slug: "github-actions"}, check_suite: {id: 102}}]
  | .workflow_runs += [{id: 3, check_suite_id: 102, name: "ai-review", path: ".github/workflows/ai-review.yml", event: "pull_request_review", head_sha: $h}]' <<<"$e7")"
case_ fail "merge group: latest ai-review run is red" "$(grp $M1 "$(qref 7 $B)" "$one_c" "$one_r" "$one_p" "$(evm 7 "$red")")" merge-group "$tmp/in"
case_ fail "merge group: evidence for another SHA than the PR head" "$(grp $M1 "$(qref 7 $B)" "$one_c" "$one_r" "$(pls 7 $H2 open)" "$(evm 7 "$e7")")" merge-group "$tmp/in"
case_ fail "merge group: evidence from a merge_group run" "$(grp $M1 "$(qref 7 $B)" "$one_c" "$one_r" "$one_p" "$(evm 7 "$(jq -c '.workflow_runs[0].event = "merge_group"' <<<"$e7")")")" merge-group "$tmp/in"
case_ fail "merge group: input not JSON" 'oops' merge-group "$tmp/in"
case_ fail "merge group: input missing" - merge-group "$tmp/in"
case_ fail "merge group: event missing" '{"compare":{},"refs":[],"pulls":{},"evidence":{}}' merge-group "$tmp/in"
case_ fail "merge group: malformed head_ref" "$(grp $M1 refs/heads/main "$one_c" "$one_r" "$one_p" "$(evm 7 "$e7")")" merge-group "$tmp/in"
case_ fail "merge group: head_ref names another PR" "$(grp $M1 "$(qref 8 $B)" "$one_c" "$one_r" "$one_p" "$(evm 7 "$e7")")" merge-group "$tmp/in"
case_ fail "merge group: commit without a queue ref" "$(grp $M1 "$(qref 7 $B)" "$one_c" '[]' "$one_p" "$(evm 7 "$e7")")" merge-group "$tmp/in"
case_ fail "merge group: chain does not start at base_sha" "$(grp $M1 "$(qref 7 $B)" "[$(cm $M1 $H2)]" "$one_r" "$one_p" "$(evm 7 "$e7")")" merge-group "$tmp/in"
case_ fail "merge group: merge commit with two parents" "$(grp $M1 "$(qref 7 $B)" "$(jq -cn --arg s $M1 --arg a $B --arg b $H '[{sha: $s, parents: [{sha: $a}, {sha: $b}]}]')" "$one_r" "$one_p" "$(evm 7 "$e7")")" merge-group "$tmp/in"
case_ fail "merge group: compare is truncated" "$(grp $M1 "$(qref 7 $B)" "$one_c" "$one_r" "$one_p" "$(evm 7 "$e7")" | jq -c '.compare.total_commits = 2')" merge-group "$tmp/in"
case_ fail "merge group: PR closed" "$(grp $M1 "$(qref 7 $B)" "$one_c" "$one_r" "$(pls 7 $H closed)" "$(evm 7 "$e7")")" merge-group "$tmp/in"
case_ fail "merge group: PR details missing" "$(grp $M1 "$(qref 7 $B)" "$one_c" "$one_r" '{}' "$(evm 7 "$e7")")" merge-group "$tmp/in"
two_c="[$(cm $M1 $B),$(cm $M2 $M1)]"; two_r="[$(rf 7 $B $M1),$(rf 9 $M1 $M2)]"; two_p="$(pls 7 $H open 9 $H2 open)"
case_ pass "merge group: two PRs, both with green evidence" "$(grp $M2 "$(qref 9 $M1)" "$two_c" "$two_r" "$two_p" "$(evm 7 "$e7" 9 "$e9")")" merge-group "$tmp/in"
case_ fail "merge group: two PRs, one without evidence" "$(grp $M2 "$(qref 9 $M1)" "$two_c" "$two_r" "$two_p" "$(evm 9 "$e9")")" merge-group "$tmp/in"
case_ fail "merge group: two PRs, the first one red" "$(grp $M2 "$(qref 9 $M1)" "$two_c" "$two_r" "$two_p" "$(evm 7 "$e7red" 9 "$e9")")" merge-group "$tmp/in"
case_ fail "merge group: two PRs, a commit without a queue ref" "$(grp $M2 "$(qref 9 $M1)" "$two_c" "[$(rf 9 $M1 $M2)]" "$two_p" "$(evm 7 "$e7" 9 "$e9")")" merge-group "$tmp/in"
if bash "$root/scripts/ai-review-gate.sh" merge-group >/dev/null 2>&1; then echo "FAIL merge group without an input file passes"; fail=1; else echo "ok   merge group without an input file"; fi
# The merge_group step in the workflow feeds the gate from the base commit, never calls the model.
if grep -q '"$gate" merge-group "$t/group.json"' "$wf" && ! grep -q 'merge queue not enabled' "$root/scripts/ai-review-gate.sh"; then echo "ok   merge_group is wired to the merge-group gate"; else echo "FAIL merge_group is not wired to the merge-group gate"; fail=1; fi

# Round limit (W10): rounds 1-3 behave as before; from round 4 on, P0/P1 still fail with "round N of 3: escalate to the
# maintainer", and only P1 passes, only with ai-review:round-limit whose latest event is "labeled" by a listed resolver
# at or after the first ai-review run on the head. S1..S4 are earlier heads; $H is the current head.
S1=a1a1a1a1a1a1a1a1a1a1a1a1a1a1a1a1a1a1a1a1; S2=a2a2a2a2a2a2a2a2a2a2a2a2a2a2a2a2a2a2a2a2
S3=a3a3a3a3a3a3a3a3a3a3a3a3a3a3a3a3a3a3a3a3
T0=2026-11-30T08:00:00Z; TH=2026-11-30T09:00:00Z; TL=2026-11-30T10:00:00Z
# hrun <id> <sha> <created_at> [event]: an ai-review.yml run for PR 42 (check suite id = 1000 + id)
hrun() { jq -cn --argjson id "$1" --arg sha "$2" --arg t "$3" --arg e "${4:-pull_request}" '{id: $id, check_suite_id: (1000 + $id),
  name: "ai-review", path: ".github/workflows/ai-review.yml", event: $e, head_sha: $sha, created_at: $t, pull_requests: [{number: 42}],
  head_branch: "feat/x", head_repository: {full_name: "o/r"}}'; }
# hcr <run id> <sha> [conclusion]: the claude-review check run of that run
hcr() { jq -cn --argjson id "$1" --arg sha "$2" --arg c "${3:-success}" '{id: (5000 + $id), name: "claude-review", head_sha: $sha,
  status: "completed", conclusion: $c, app: {slug: "github-actions"}, check_suite: {id: (1000 + $id)}}'; }
# lev <labeled|unlabeled> <login> <created_at> [id] [label]
lev() { jq -cn --arg e "$1" --arg a "$2" --arg t "$3" --argjson id "${4:-1}" --arg l "${5:-ai-review:round-limit}" \
  '{id: $id, event: $e, actor: {login: $a}, created_at: $t, label: {name: $l}}'; }
# hist <n earlier reviewed heads 0..3> <events json array>: history for PR 42 whose current head $H was first seen at TH
hist() { local shas=("$S1" "$S2" "$S3") w=() c=() i
  for ((i = 0; i < $1; i++)); do w+=("$(hrun $((i + 1)) "${shas[$i]}" $T0)"); c+=("$(hcr $((i + 1)) "${shas[$i]}")"); done
  w+=("$(hrun 9 $H $TH)")
  fixture jq -cn --argjson e "$2" --args '{pr: 42, head_repo: "o/r", head_ref: "feat/x",
    workflow_runs: [$ARGS.positional[0:'"${#w[@]}"'][] | fromjson], check_runs: [$ARGS.positional['"${#w[@]}"':][] | fromjson], events: $e}' \
    "${w[@]}" "${c[@]+"${c[@]}"}"; }
pf() { printf '{"id":"f1","rule":"8","severity":"blocker","priority":"%s","file":"a.go","line_start":3,"problem":"p","scenario":"s","fix":"x"}' "$1"; }
ok_label="[$(lev labeled boss $TL)]"
# rc_ <pass|fail> <name> <review output> <history> [resolvers] [expected text]
rc_() { printf '%s' "$4" > "$tmp/hist"; case_ "$1" "$2" "$3" review "$tmp/in" $H "$tmp/hist" "${5-boss}"
  if [[ -n "${6:-}" ]]; then if grep -qF -- "$6" "$tmp/out"; then echo "ok   $2: says '$6'"; else echo "FAIL $2: missing '$6'"; cat "$tmp/out"; fail=1; fi; fi; }
for n in 0 1 2; do
  rc_ fail "claude round $((n + 1)): P1 blocker fails as usual" "$(out $H "$(pf P1)")" "$(hist $n "$ok_label")" boss "(round $((n + 1)) of 3)"
done
rc_ pass "claude round 1: no blocker passes" "$(out $H "$(f major '"a.go"' 3)")" "$(hist 0 '[]')"
rc_ fail "claude round 4: P1 without the label escalates" "$(out $H "$(pf P1)")" "$(hist 3 '[]')" boss "round 4 of 3: escalate to the maintainer"
rc_ pass "claude round 4: P1 with a resolver's label passes" "$(out $H "$(pf P1)")" "$(hist 3 "$ok_label")" boss "accepted by boss"
rc_ fail "claude round 4: P0 with a resolver's label still fails" "$(out $H "$(pf P0)")" "$(hist 3 "$ok_label")" boss "P0 findings are never accepted"
rc_ fail "claude round 4: blocker without a priority is P0" "$(out $H "$(f blocker '"a.go"' 3)")" "$(hist 3 "$ok_label")" boss "never accepted"
rc_ fail "claude round 4: P1 and P0 with the label fail" "$(out $H "$(pf P1),$(pf P0)")" "$(hist 3 "$ok_label")"
rc_ fail "claude round 4: label from a non-resolver is ignored" "$(out $H "$(pf P1)")" "$(hist 3 "[$(lev labeled mallory $TL)]")" boss "not in AI_REVIEW_RESOLVERS"
rc_ fail "claude round 4: empty resolver list trusts nobody" "$(out $H "$(pf P1)")" "$(hist 3 "$ok_label")" ''
rc_ fail "claude round 4: label removed after it was added" "$(out $H "$(pf P1)")" "$(hist 3 "[$(lev labeled boss $TL 1),$(lev unlabeled boss 2026-11-30T11:00:00Z 2)]")"
rc_ fail "claude round 4: resolver's label older than the head is stale" "$(out $H "$(pf P1)")" "$(hist 3 "[$(lev labeled boss $T0)]")" boss "stale"
rc_ fail "claude round 4: another label by a resolver does not count" "$(out $H "$(pf P1)")" "$(hist 3 "[$(lev labeled boss $TL 1 ai-review:passed)]")"
rc_ fail "claude round 4: resolver re-labels after a non-resolver" "$(out $H "$(pf P1)")" "$(hist 3 "[$(lev labeled boss $TL 1),$(lev unlabeled boss 2026-11-30T10:30:00Z 2),$(lev labeled mallory 2026-11-30T11:00:00Z 3)]")"
# Rounds count only successful claude-review jobs of trusted ai-review runs of this PR, on distinct heads.
h3red="$(hist 3 "$ok_label" | jq -c '.check_runs[2].conclusion = "failure"')"
rc_ fail "claude: a failed claude-review job is not a round" "$(out $H "$(pf P1)")" "$h3red" boss "(round 3 of 3)"
h3dup="$(hist 3 "$ok_label" | jq -c '.workflow_runs[2].head_sha = "'$S2'" | .check_runs[2].head_sha = "'$S2'"')"
rc_ fail "claude: two reviews of one head are one round" "$(out $H "$(pf P1)")" "$h3dup" boss "(round 3 of 3)"
h3other="$(hist 3 "$ok_label" | jq -c '.workflow_runs[2].pull_requests = [{number: 7}] | .workflow_runs[2].head_repository.full_name = "fork/r"')"
rc_ fail "claude: a run of another PR is not a round" "$(out $H "$(pf P1)")" "$h3other" boss "(round 3 of 3)"
h3wf="$(hist 3 "$ok_label" | jq -c '.workflow_runs[2].path = ".github/workflows/sneaky.yml"')"
rc_ fail "claude: a run of another workflow is not a round" "$(out $H "$(pf P1)")" "$h3wf" boss "(round 3 of 3)"
rc_ fail "claude: history not JSON" "$(out $H "$(pf P1)")" 'oops'
rc_ fail "claude: history malformed" "$(out $H "$(pf P1)")" '{"pr":42}'
case_ fail "unknown priority" "$(out $H "$(pf P2)")" review "$tmp/in" $H
case_ fail "P1 blocker without history fails" "$(out $H "$(pf P1)")" review "$tmp/in" $H
case_ pass "P1 on a major is ignored" "$(out $H '{"id":"f1","rule":"8","severity":"major","priority":"P1","file":"a.go","line_start":3,"problem":"p","scenario":"s","fix":"x"}')" review "$tmp/in" $H
# Codex path: rounds are distinct heads with a connector review or a completed state comment, plus the head.
# cxr <n earlier heads reviewed> <head inline badge comment>: Codex reviews of S1..Sn (P2) and of the head
cxr() { local shas=("$S1" "$S2" "$S3") a=() i; for ((i = 0; i < $1; i++)); do a+=("$(ri $((i + 1)) "${shas[$i]}" 'Codex Review' "$(jq -cn --arg a "$p2i" '[$a]')")"); done
  a+=("$(ri 9 $H 'Codex Review' "$(jq -cn --arg a "$2" '[$a]')")"); local IFS=,; printf '[%s]' "${a[*]}"; }
# xc_ <pass|fail> <name> <reviews> <history> [resolvers] [expected text]
xc_() { printf '%s' "$4" > "$tmp/hist"; echo '[]' > "$tmp/ic"; case_ "$1" "$2" "$3" codex "$tmp/in" $H "$tmp/ic" "$tmp/hist" "${5-boss}"
  if [[ -n "${6:-}" ]]; then if grep -qF -- "$6" "$tmp/out"; then echo "ok   $2: says '$6'"; else echo "FAIL $2: missing '$6'"; cat "$tmp/out"; fail=1; fi; fi; }
p0i='![P0 Badge](https://img.shields.io/badge/P0-red?style=flat) data loss'
for n in 0 1 2; do
  xc_ fail "codex round $((n + 1)): P1 fails as usual, even with the label" "$(cxr $n "$p1i")" "$(hist 0 "$ok_label")" boss "(round $((n + 1)) of 3)"
done
xc_ fail "codex round 4: P1 without the label escalates" "$(cxr 3 "$p1i")" "$(hist 0 '[]')" boss "round 4 of 3: escalate to the maintainer"
xc_ pass "codex round 4: P1 with a resolver's label passes" "$(cxr 3 "$p1i")" "$(hist 0 "$ok_label")" boss "accepted by boss"
xc_ fail "codex round 4: P0 with a resolver's label still fails" "$(cxr 3 "$p0i")" "$(hist 0 "$ok_label")" boss "P0 findings are never accepted"
xc_ fail "codex round 4: label from a non-resolver is ignored" "$(cxr 3 "$p1i")" "$(hist 0 "[$(lev labeled mallory $TL)]")" boss "not in AI_REVIEW_RESOLVERS"
xc_ fail "codex round 4: stale label" "$(cxr 3 "$p1i")" "$(hist 0 "[$(lev labeled boss $T0)]")" boss "stale"
printf '%s' "$(hist 0 "$ok_label")" > "$tmp/hist"; printf '[%s]' "$(ic 1 "$cx" $TL "$(sb "$(st $H completed true)")")" > "$tmp/ic"
case_ fail "codex round 4: P1 on the head accepted, an unresolved P0 on an older head still fails" \
  "$(cxr 3 "$p1i" | jq -c --arg a "$p0i" '.[0].inline = [$a] | .[0].body = $a')" codex "$tmp/in" $H "$tmp/ic" "$tmp/hist" boss
# Unresolved P1 via the state comment, rounds from the state comments.
sc() { ic "$1" "$cx" "$2" "$(sb "$(st "$3" completed "$4")")"; }
printf '%s' "$(hist 0 "$ok_label")" > "$tmp/hist"
printf '[%s,%s,%s,%s]' "$(sc 1 $T0 $S1 false)" "$(sc 2 $T0 $S2 false)" "$(sc 3 $T0 $S3 false)" "$(sc 4 $TL $H true)" > "$tmp/ic"
case_ pass "codex round 4 from state comments: unresolved P1 with the label passes" "[$(ri 1 $S3 'Codex Review' "$(jq -cn --arg a "$p1i" '[$a]')")]" codex "$tmp/in" $H "$tmp/ic" "$tmp/hist" boss
printf '[%s,%s,%s]' "$(sc 2 $T0 $S2 false)" "$(sc 3 $T0 $S3 false)" "$(sc 4 $TL $H true)" > "$tmp/ic"
case_ fail "codex round 3 from state comments: unresolved P1 with the label fails" "[$(ri 1 $S3 'Codex Review' "$(jq -cn --arg a "$p1i" '[$a]')")]" codex "$tmp/in" $H "$tmp/ic" "$tmp/hist" boss
# Workflow wiring (static): blind review inputs and round-limit history.
pr_prompt="$(awk '/^          prompt: \|/{p=1; next} p && /^  [a-z]/{p=0} p' "$wf")"
if [[ -n "$pr_prompt" ]] && ! grep -qE 'pull_request\.(title|body)|PR_BODY' <<<"$pr_prompt" && grep -q 'untrusted' <<<"$pr_prompt" \
  && grep -q 'not given the pull request title, description, comments or commit messages' <<<"$pr_prompt"; then
  echo "ok   reviewer prompt carries no PR title/body and calls PR metadata untrusted"; else echo "FAIL reviewer prompt: PR metadata"; fail=1; fi
if ! grep -q 'pull_request\.title' "$wf" && [[ "$(grep -c 'pull_request\.body' "$wf")" == 1 ]] && grep -q 'PR_BODY: ${{ github.event.pull_request.body }}' "$wf" \
  && [[ "$(grep 'PR_BODY' "$wf" | grep -v 'PR_BODY: ' | grep -cvE 'grep -oi?E .*<<<"\$PR_BODY"')" == 0 ]] && ! grep -q 'PR_BODY.*review-input' "$wf"; then
  echo "ok   PR body is used only to extract spec paths"; else echo "FAIL PR body reaches the reviewer"; fail=1; fi
if grep -qF 'Read(/${{ runner.temp }}/**)' "$wf" && grep -qF 'Read(/${{ github.workspace }}/.git/**)' "$wf"; then
  echo "ok   reviewer cannot read the event payload or git objects"; else echo "FAIL reviewer can read the event payload or git objects"; fail=1; fi
if grep -qF '"$gate" review "$t/review.json" "$HEAD_SHA" "${hist[@]}"' "$wf" && grep -qF '"$gate" codex "$t/reviews.json" "$HEAD_SHA" "$t/ic.json" "${hist[@]}"' "$wf" \
  && grep -qF 'hist=("$t/history.json" "$RESOLVERS")' "$wf"; then
  echo "ok   review and codex gates get the round history"; else echo "FAIL round history not wired"; fail=1; fi

# Diff and author family.
case_ fail "empty diff" $'\n \n' diff "$tmp/in"
case_ pass "non-empty diff" $'diff --git a/x b/x\n+y\n' diff "$tmp/in"
fam() { local got; got="$(bash "$root/scripts/ai-review-gate.sh" family "$1" 2>/dev/null)"; if [[ "$got" == "$2" ]]; then echo "ok   family $1 = $2"; else echo "FAIL family $1: got '$got', want $2"; fail=1; fi; }
fam 'pgairlock-claude-a[bot]' claude
fam 'pgairlock-codex-b[bot]' codex
fam 'some-human' unknown
fam 'pgairlock-claude-a' unknown
fam 'evil-pgairlock-claude-a[bot]' unknown
# Behaviour: the wrapper pattern used in the gate step keeps a failing status under the step's shell options.
out="$(bash -e -c 't=$(mktemp -d); { echo gate; exit 3; } 2>&1 | tee "$t/g.txt"; rc=${PIPESTATUS[0]}; exit "$rc"' >/dev/null 2>&1; echo $?)"
[[ "$out" == 3 ]] && echo "ok   tee wrapper keeps a failing gate status" || { echo "FAIL tee wrapper lost the gate status ($out)"; fail=1; }
# Workflow wiring (static): the gate step must keep the gate's exit status through the tee pipeline, and the
# schema handed to the reviewer must not carry a $schema meta reference (the CLI rejects unknown metaschemas).
if grep -q '| tee "$t/gate.txt"; rc=${PIPESTATUS\[0\]}' "$wf" && ! grep -q '| tee "$t/gate.txt" || rc=' "$wf"; then echo "ok   gate exit status survives the tee pipeline"; else echo "FAIL gate exit status is lost in the tee pipeline"; fail=1; fi
if grep -q 'del(."$schema")' "$wf" && grep -q 'jq -ce .del(."\$schema"). .ai/review-output.schema.json)" || {' "$wf"; then echo "ok   reviewer schema has no \$schema reference"; else echo "FAIL reviewer schema keeps \$schema"; fail=1; fi
if grep -q '"$gate" resolved "$t/th.json" "$RESOLVERS"' "$wf" && grep -q 'RESOLVERS: ${{ vars.AI_REVIEW_RESOLVERS }}' "$wf" && grep -q 'select(.id as $id | $x\[0\] | index($id) | not)' "$wf"; then echo "ok   maintainer-resolved threads are dropped before the codex gate"; else echo "FAIL resolved threads are not wired into the codex gate"; fail=1; fi
# Re-run after the Codex state comment (no review event fires in the no-findings case).
rr="$root/.github/workflows/ai-review-rerun.yml"
chk() { if [[ -f "$rr" ]] && grep -qE -- "$2" "$rr"; then echo "ok   rerun workflow: $1"; else echo "FAIL rerun workflow: $1"; fail=1; fi; }
chk "issue_comment trigger" '^  issue_comment:$'
chk "created and edited comments" '^    types: \[created, edited\]$'
chk "PR comments only" "github\.event\.issue\.pull_request"
chk "connector bot only" "github\.event\.comment\.user\.login == 'chatgpt-codex-connector\[bot\]'"
chk "state comments only" "contains\(github\.event\.comment\.body, 'codex-review-state:v1'\)"
chk "only completed states re-run" 'status.:.completed'
chk "actions: write" '^  actions: write$'
chk "pull-requests: read" '^  pull-requests: read$'
chk "contents: read" '^  contents: read$'
chk "re-runs every failed ai-review run on the head" 'gh run list .*--workflow ai-review\.yml --commit .*--limit 20'
if [[ -f "$rr" ]] && [[ "$(grep -cE '^  [a-z-]+: (read|write|none)$' "$rr")" == 3 ]] && ! grep -qE 'pull_request\.head|refs/pull|github\.head_ref' "$rr"; then
  echo "ok   rerun workflow: no other permission, nothing from the PR checked out"; else echo "FAIL rerun workflow: extra permission or PR ref"; fail=1; fi
if [[ -e "$tmp/fixture-error" ]]; then echo "FAIL a test fixture did not build"; fail=1; fi
exit $fail
