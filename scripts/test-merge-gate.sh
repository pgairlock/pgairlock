#!/usr/bin/env bash
# Tests scripts/merge-pr.sh with a fake `gh` on PATH. Rejected cases must never call `gh pr merge`.
set -uo pipefail
root="$(cd "$(dirname "$0")/.." && pwd)"
tmp="$(mktemp -d)"; trap 'rm -rf "$tmp"' EXIT
cat > "$tmp/gh" <<'EOF'
#!/usr/bin/env bash
case "$1 $2" in
  "pr view") cat "$FAKE_PR_JSON" ;;
  "pr merge") echo "$*" >> "$FAKE_MERGE_LOG" ;;
  "api user") echo "maintainer" ;;
  *) echo "unexpected gh call: $*" >&2; exit 9 ;;
esac
EOF
chmod +x "$tmp/gh"
export PATH="$tmp:$PATH" FAKE_PR_JSON="$tmp/pr.json" FAKE_MERGE_LOG="$tmp/merge.log"

checks_ok='[{"name":"build + unit","conclusion":"SUCCESS"},{"name":"integration (postgres 17)","conclusion":"SUCCESS"},{"name":"private-check","conclusion":"SUCCESS"},{"name":"gitleaks","conclusion":"SUCCESS"},{"name":"govulncheck","conclusion":"SUCCESS"},{"name":"harness (hooks + agents)","conclusion":"SUCCESS"},{"name":"conventional PR title","conclusion":"SUCCESS"},{"name":"codeql (go)","conclusion":"SUCCESS"}]'
pr() { # labels(json array) checks(json) comments(json)
  jq -n --argjson l "$1" --argjson c "$2" --argjson m "$3" \
    '{isDraft:false, mergeable:"MERGEABLE", headRefOid:"abc123", labels:($l|map({name:.})), statusCheckRollup:$c, comments:$m}' > "$FAKE_PR_JSON"; }
approve() { jq -n --arg a "$1" --arg r "$2" --arg s "${3:-abc123}" '{author:{login:$a}, body:("<!-- ai-review:" + $r + " approve sha=" + $s + " -->\nlooks fine")}'; }
fail=0
expect() { local want="$1" name="$2"; rm -f "$FAKE_MERGE_LOG"; bash "$root/scripts/merge-pr.sh" 7 >/dev/null 2>&1; local got=$?
  local merged=no; [[ -s "$FAKE_MERGE_LOG" ]] && merged=yes
  if [[ "$want" == "merge" && "$got" == 0 && "$merged" == yes ]] || [[ "$want" == "refuse" && "$got" != 0 && "$merged" == no ]]; then echo "ok   $name"; else echo "FAIL $name (exit $got, merged $merged)"; fail=1; fi; }

one="[$(approve maintainer codex)]"
pr '["ai-review:passed"]' "$checks_ok" "$one";                                                     expect merge  "all green, reviewed"
grep -q -- '--match-head-commit abc123' "$FAKE_MERGE_LOG" && echo "ok   merge bound to inspected head" || { echo "FAIL merge not bound to head"; fail=1; }
pr '[]' "$checks_ok" '[]';                                                                         expect refuse "no approval marker"
pr '["ai-review:passed"]' "$checks_ok" "[$(approve maintainer codex def456)]";                    expect refuse "approval for an older commit"
pr '["ai-review:passed","ai-review:changes"]' "$checks_ok" "$one";                                   expect refuse "changes requested"
pr '["ai-review:passed"]' "$(jq 'map(select(.name != "codeql (go)"))' <<<"$checks_ok")" "$one";      expect refuse "required check missing"
pr '["ai-review:passed"]' "$(jq 'map(if .name=="gitleaks" then .conclusion="FAILURE" else . end)' <<<"$checks_ok")" "$one"; expect refuse "required check failed"
pr '["ai-review:passed"]' "$(jq 'map(if .name=="gitleaks" then .conclusion="SKIPPED" else . end)' <<<"$checks_ok")" "$one"; expect refuse "required check skipped"
two="[$(approve maintainer codex),$(approve maintainer second)]"
pr '["ai-review:passed","risk:high"]' "$checks_ok" "$two";                                         expect merge  "risk:high with two distinct trusted reviewers"
pr '["ai-review:passed","risk:high"]' "$checks_ok" "[$(approve maintainer codex),$(approve maintainer codex)]"; expect refuse "risk:high duplicate reviewer"
pr '["ai-review:passed","risk:high"]' "$checks_ok" "[$(approve maintainer codex),$(approve stranger second)]";  expect refuse "risk:high untrusted author"
pr '["ai-review:passed","risk:high"]' "$checks_ok" "[$(approve maintainer codex),{\"author\":{\"login\":\"maintainer\"},\"body\":\"quote: <!-- ai-review:second approve -->\"}]"; expect refuse "risk:high marker not at start"
exit $fail
