#!/usr/bin/env bash
# Tests scripts/merge-pr.sh with a fake `gh` on PATH. Rejected cases must never call `gh pr merge`.
set -uo pipefail
root="$(cd "$(dirname "$0")/.." && pwd)"
tmp="$(mktemp -d)"; trap 'rm -rf "$tmp"' EXIT
cat > "$tmp/gh" <<'EOF'
#!/usr/bin/env bash
case "$1 $2" in
  "pr view") # FAKE_PR_SEQ: optional dir of 1.json, 2.json, ... served in order (last one repeats)
    if [[ -n "${FAKE_PR_SEQ:-}" ]]; then n=$(( $(cat "$FAKE_PR_SEQ/count" 2>/dev/null || echo 0) + 1 )); echo "$n" > "$FAKE_PR_SEQ/count"
      f="$FAKE_PR_SEQ/$n.json"; [[ -f "$f" ]] || f="$(ls "$FAKE_PR_SEQ"/*.json | sort -V | tail -1)"; cat "$f"
    else cat "$FAKE_PR_JSON"; fi ;;
  "pr merge") echo "$*" >> "$FAKE_MERGE_LOG"; echo "merge" >> "$FAKE_MERGE_LOG.order" ;;
  "pr list") [[ " $* " == *" --limit 1000 "* ]] || { echo "pr list without --limit 1000" >&2; exit 9; }; printf '%s\n' ${FAKE_CHILDREN:-} ;;
  "pr edit") echo "$*" >> "$FAKE_MERGE_LOG.edits"; echo "edit $3" >> "$FAKE_MERGE_LOG.order"; [[ -z "${FAKE_EDIT_FAIL:-}" ]] ;;
  "api user") echo "maintainer" ;;
  *) echo "unexpected gh call: $*" >&2; exit 9 ;;
esac
EOF
chmod +x "$tmp/gh"
export PATH="$tmp:$PATH" FAKE_PR_JSON="$tmp/pr.json" FAKE_MERGE_LOG="$tmp/merge.log" PGAIRLOCK_REVIEW_AUTHOR=maintainer

checks_ok='[{"name":"build + unit","conclusion":"SUCCESS"},{"name":"integration (all versions)","conclusion":"SUCCESS"},{"name":"private-check","conclusion":"SUCCESS"},{"name":"gitleaks","conclusion":"SUCCESS"},{"name":"govulncheck","conclusion":"SUCCESS"},{"name":"harness (hooks + agents)","conclusion":"SUCCESS"},{"name":"conventional PR title","conclusion":"SUCCESS"},{"name":"codeql (go)","conclusion":"SUCCESS"}]'
pr() { # labels(json array; change:expand added unless a change:* label is given) checks(json) comments(json) [files(json)]
  local l="$1"; jq -e 'any(.[]; startswith("change:"))' <<<"$l" >/dev/null || l="$(jq -c '. + ["change:expand"]' <<<"$l")"
  jq -n --argjson l "$l" --argjson c "$2" --argjson m "$3" --argjson f "${4:-[]}" --argjson cf "${5:-null}" --arg b "" --arg au "${FAKE_AUTHOR:-agent-bot}" \
    '{author:{login:$au}, isDraft:false, mergeable:"MERGEABLE", headRefOid:"abc123", headRefName:"feat/x", baseRefName:"main", body:$b, labels:($l|map({name:.})), statusCheckRollup:$c, comments:$m, files:$f, changedFiles:($cf // ($f|length))}' > "$FAKE_PR_JSON"; }
approve() { jq -n --arg a "$1" --arg r "$2" --arg s "${3:-abc123}" '{author:{login:$a}, body:("<!-- ai-review:" + $r + " approve sha=" + $s + " -->\nlooks fine")}'; }
fail=0
expect() { local want="$1" name="$2"; rm -f "$FAKE_MERGE_LOG"; bash "$root/scripts/merge-pr.sh" 7 >/dev/null 2>&1; local got=$?
  local merged=no; [[ -s "$FAKE_MERGE_LOG" ]] && merged=yes
  if [[ "$want" == "merge" && "$got" == 0 && "$merged" == yes ]] || [[ "$want" == "refuse" && "$got" != 0 && "$merged" == no ]]; then echo "ok   $name"; else echo "FAIL $name (exit $got, merged $merged)"; fail=1; fi; }

one="[$(approve maintainer codex)]"
pr '[]' "$checks_ok" "$one";                                                                       expect merge  "all green, reviewed (no label needed)"
grep -q -- '--match-head-commit abc123' "$FAKE_MERGE_LOG" && echo "ok   merge bound to inspected head" || { echo "FAIL merge not bound to head"; fail=1; }
# W6: main requires a merge queue, so the merge command enqueues (--auto) instead of merging directly.
grep -q -- '--squash --auto' "$FAKE_MERGE_LOG" && ! grep -q -- '--delete-branch' "$FAKE_MERGE_LOG" && echo "ok   merge goes through the merge queue" || { echo "FAIL merge does not enqueue"; fail=1; }
ai_ok="$(jq -c '. + [{"__typename":"CheckRun","name":"ai-review","workflowName":"ai-review","conclusion":"SUCCESS"}]' <<<"$checks_ok")"
ai_fail="$(jq -c '. + [{"name":"ai-review","conclusion":"FAILURE"}]' <<<"$checks_ok")"
pr '[]' "$ai_ok" '[]';                                                                            expect merge  "green ai-review check without a marker"
pr '["status:blocked"]' "$checks_ok" "$one";                                                     expect refuse "status:blocked set by a maintainer"
pr '[]' "$(jq -c '. + [{"__typename":"StatusContext","context":"ai-review","state":"SUCCESS"}]' <<<"$checks_ok")" '[]'; expect refuse "a commit status named ai-review cannot approve"
pr '[]' "$(jq -c '. + [{"__typename":"CheckRun","name":"ai-review","workflowName":"other","conclusion":"SUCCESS"}]' <<<"$checks_ok")" '[]'; expect refuse "an ai-review check from another workflow cannot approve"
pr '[]' "$ai_ok" '[]' '[{"path":".github/workflows/ai-review.yml"}]'; expect refuse "a workflow change is not approved by its own ai-review check"
pr '[]' "$ai_ok" "$one" '[{"path":".github/workflows/ai-review.yml"}]'; expect merge  "a workflow change merges with the maintainer marker"
pr '[]' "$ai_ok" '[]' '[{"path":"a.go"}]' 150; expect refuse "a truncated file list fails closed"
pr '[]' "$ai_ok" '[]' '[{"path":"a.go"}]' 150 >/dev/null; jq 'del(.files)' "$FAKE_PR_JSON" > "$FAKE_PR_JSON.t" && mv "$FAKE_PR_JSON.t" "$FAKE_PR_JSON"; expect refuse "a missing file list fails closed"
pr '[]' "$ai_ok" '[]' '[{"path":".github/workflows/old.yml"}]'; expect refuse "a deleted or renamed workflow counts as a workflow change"
pr '[]' "$ai_fail" '[]';                                                                          expect refuse "failed ai-review check without a marker"
pr '[]' "$ai_fail" "$one";                                                                        expect merge  "maintainer marker overrides a failed ai-review"
FAKE_AUTHOR=maintainer pr '[]' "$ai_fail" "$one";                                                  expect refuse "a marker by the PR's own author does not override (self-approval)"
FAKE_AUTHOR=maintainer pr '[]' "$ai_ok" '[]';                                                     expect merge  "the maintainer's own PR with every check green merges"
pr '[]' "$(jq -c '. + [{"name":"gitleaks extra","conclusion":"FAILURE"}]' <<<"$ai_fail")" "$one"; expect refuse "marker does not override other failed checks"
pr '[]' "$checks_ok" '[]';                                                                         expect refuse "no approval marker"
pr '["ai-review:passed"]' "$checks_ok" "[$(approve maintainer codex def456)]";                    expect refuse "approval for an older commit"
pr '["ai-review:passed","ai-review:changes"]' "$checks_ok" "$one";                                   expect refuse "changes requested"
pr '["ai-review:passed"]' "$(jq 'map(select(.name != "codeql (go)"))' <<<"$checks_ok")" "$one";      expect refuse "required check missing"
pr '[]' "$(jq -c 'map(if .name=="integration (all versions)" then .name="integration (postgres 17)" else . end)' <<<"$checks_ok")" "$one"; expect refuse "one green postgres version does not replace the all-versions aggregate"
pr '["ai-review:passed"]' "$(jq 'map(if .name=="gitleaks" then .conclusion="FAILURE" else . end)' <<<"$checks_ok")" "$one"; expect refuse "required check failed"
pr '["ai-review:passed"]' "$(jq 'map(if .name=="gitleaks" then .conclusion="SKIPPED" else . end)' <<<"$checks_ok")" "$one"; expect refuse "required check skipped"
two="[$(approve maintainer codex),$(approve maintainer second)]"
pr '["risk:high"]' "$checks_ok" "$one";                                                          expect merge  "risk:high with one trusted Codex approval"
pr '["risk:high"]' "$checks_ok" "[$(approve maintainer second)]";                                expect refuse "second reviewer alone is not the gate"
pr '["risk:high"]' "$checks_ok" "[$(approve stranger codex)]";                                   expect refuse "untrusted Codex marker"
pr '["risk:high"]' "$checks_ok" "[{\"author\":{\"login\":\"maintainer\"},\"body\":\"quote:\\n<!-- ai-review:codex approve sha=abc123 -->\"}]"; expect refuse "marker on a later line"
pr '["risk:high"]' "$checks_ok" "[{\"author\":{\"login\":\"maintainer\"},\"body\":\"x<!-- ai-review:codex approve sha=abc123 -->\"}]"; expect refuse "marker with prefix"
pr '["change:new"]' "$checks_ok" "$one";                                                         expect merge  "change type new with one Codex approval"
pr '["change:new"]' "$checks_ok" "$two";                                                         expect merge  "Codex plus second reviewer"
pr '["change:reuse","change:new"]' "$checks_ok" "$two";                                          expect refuse "two change labels"
jq -n --argjson c "$checks_ok" --argjson m "$one" '{isDraft:false, mergeable:"MERGEABLE", headRefOid:"abc123", body:"- [x] reuse", labels:[], statusCheckRollup:$c, comments:$m}' > "$FAKE_PR_JSON"; expect refuse "no change label (body checkbox ignored)"
(unset PGAIRLOCK_REVIEW_AUTHOR; pr '[]' "$checks_ok" "$one"; rm -f "$FAKE_MERGE_LOG"; bash "$root/scripts/merge-pr.sh" 7 >/dev/null 2>&1; rc=$?; [[ $rc != 0 && ! -s "$FAKE_MERGE_LOG" ]]) && echo "ok   no trusted identity configured refuses" || { echo "FAIL missing trusted identity did not refuse"; fail=1; }
pr '["change:reuse"]' "$checks_ok" "$one";                                                       expect merge  "change type reuse with one reviewer"
pr '["change:combine"]' "$checks_ok" "$one";                                                     expect merge  "change type combine with one reviewer"
pr '[]' "$(jq '. + [{"name":"extra lint","conclusion":"FAILURE"}]' <<<"$checks_ok")" "$one";      expect refuse "non-required check failed"
pr '[]' "$checks_ok" "$one"; jq '.isDraft=true' "$FAKE_PR_JSON" > "$tmp/d.json" && mv "$tmp/d.json" "$FAKE_PR_JSON"; expect refuse "draft PR"
pr '[]' "$checks_ok" "$one"; jq '.mergeable="CONFLICTING"' "$FAKE_PR_JSON" > "$tmp/d.json" && mv "$tmp/d.json" "$FAKE_PR_JSON"; expect refuse "not mergeable"
old_fail="$(jq '. + [{"name":"gitleaks","conclusion":"FAILURE","startedAt":"2026-01-01T00:00:00Z"}] | map(if .name=="gitleaks" and .startedAt==null then .startedAt="2026-01-02T00:00:00Z" else . end)' <<<"$checks_ok")"
pr '[]' "$old_fail" "$one";                                                                        expect merge  "older failed run superseded by a newer success"
new_fail="$(jq '. + [{"name":"gitleaks","conclusion":"FAILURE","startedAt":"2026-01-03T00:00:00Z"}] | map(if .name=="gitleaks" and .startedAt==null then .startedAt="2026-01-02T00:00:00Z" else . end)' <<<"$checks_ok")"
pr '[]' "$new_fail" "$one";                                                                        expect refuse "newer failed run wins over an older success"
two_wf="$(jq '. + [{"name":"gitleaks","workflowName":"other","conclusion":"FAILURE","startedAt":"2026-01-01T00:00:00Z"}] | map(if .name=="gitleaks" and .startedAt==null then .startedAt="2026-01-02T00:00:00Z" else . end)' <<<"$checks_ok")"
pr '[]' "$two_wf" "$one";                                                                          expect refuse "same-named check from another workflow is not a rerun"
unstarted="$(jq '. + [{"name":"gitleaks","status":"QUEUED","conclusion":null,"state":"PENDING"}] | map(if .name=="gitleaks" and .startedAt==null and .status==null then .startedAt="2026-01-02T00:00:00Z" else . end)' <<<"$checks_ok")"
pr '[]' "$unstarted" "$one";                                                                       expect refuse "unstarted rerun is not hidden by an older success"
tied="$(jq '. + [{"name":"gitleaks","conclusion":"FAILURE","startedAt":"2026-01-02T00:00:00Z"}] | map(if .name=="gitleaks" and .startedAt==null then .startedAt="2026-01-02T00:00:00Z" else . end)' <<<"$checks_ok")"
pr '[]' "$tied" "$one";                                                                            expect refuse "tied timestamps keep all runs"
ctx="$(jq '. + [{"context":"ext/ci","state":"FAILURE","createdAt":"2026-01-01T00:00:00Z"},{"context":"ext/ci","state":"SUCCESS","createdAt":"2026-01-02T00:00:00Z"}]' <<<"$checks_ok")"
pr '[]' "$ctx" "$one";                                                                             expect merge  "status contexts ordered by createdAt"
collide="$(jq '. + [{"__typename":"CheckRun","name":"ext/ci","conclusion":"FAILURE","startedAt":"2026-01-01T00:00:00Z"},{"__typename":"StatusContext","context":"ext/ci","state":"SUCCESS","createdAt":"2026-01-02T00:00:00Z"}]' <<<"$checks_ok")"
pr '[]' "$collide" "$one";                                                                         expect refuse "check run and status context with the same name never merge identities"
tied2="$(jq 'map(if .name=="gitleaks" then .startedAt="2026-01-02T00:00:00Z" else . end) | [{"name":"gitleaks","conclusion":"FAILURE","startedAt":"2026-01-02T00:00:00Z"}] + .' <<<"$checks_ok")"
pr '[]' "$tied2" "$one";                                                                           expect refuse "tie with the failure listed first still refuses"
pr '[]' "$checks_ok" "$one"; jq '.mergeable="UNKNOWN"' "$FAKE_PR_JSON" > "$tmp/d.json" && mv "$tmp/d.json" "$FAKE_PR_JSON"
PGAIRLOCK_MERGEABLE_POLLS=2 PGAIRLOCK_MERGEABLE_WAIT=0 expect refuse "mergeability still unknown after polling refuses"
seq="$tmp/seq"; mkdir -p "$seq"
pr '[]' "$checks_ok" "[]"; jq '.mergeable="UNKNOWN"' "$FAKE_PR_JSON" > "$seq/1.json"   # first answer: unknown, and no approvals yet
pr '[]' "$checks_ok" "$one"; cp "$FAKE_PR_JSON" "$seq/2.json"                          # refreshed answer: mergeable + approved
FAKE_PR_SEQ="$seq" PGAIRLOCK_MERGEABLE_POLLS=3 PGAIRLOCK_MERGEABLE_WAIT=0 expect merge "polls UNKNOWN then decides on the refreshed answer"
[[ "$(cat "$seq/count")" -ge 2 ]] && echo "ok   gh pr view was called again after UNKNOWN" || { echo "FAIL no re-poll"; fail=1; }
rm -rf "$seq"; mkdir -p "$seq"
pr '[]' "$checks_ok" "$one"; jq '.mergeable="UNKNOWN"' "$FAKE_PR_JSON" > "$seq/1.json"
jq '.mergeable="CONFLICTING"' "$FAKE_PR_JSON" > "$seq/2.json"
FAKE_PR_SEQ="$seq" PGAIRLOCK_MERGEABLE_POLLS=3 PGAIRLOCK_MERGEABLE_WAIT=0 expect refuse "UNKNOWN then CONFLICTING refuses"
rm -f "$FAKE_MERGE_LOG.edits" "$FAKE_MERGE_LOG.order"; pr '[]' "$checks_ok" "$one"
FAKE_CHILDREN="11 12" expect merge "stacked children are retargeted before merge"
grep -q -- 'pr edit 11 --base main' "$FAKE_MERGE_LOG.edits" && grep -q -- 'pr edit 12 --base main' "$FAKE_MERGE_LOG.edits" && echo "ok   both children retargeted to main" || { echo "FAIL children not retargeted"; fail=1; }
[[ "$(tr '\n' ' ' < "$FAKE_MERGE_LOG.order")" == "edit 11 edit 12 merge " ]] && echo "ok   retargets happen before the merge" || { echo "FAIL order: $(tr '\n' ' ' < "$FAKE_MERGE_LOG.order")"; fail=1; }
FAKE_CHILDREN="11" FAKE_EDIT_FAIL=1 expect refuse "failed retarget refuses the merge"
exit $fail
