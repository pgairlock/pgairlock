#!/usr/bin/env bash
# Deterministic merge gate for the maintainer's orchestrator. Merges a PR only if:
#   - every required check is present and green (enforced here while branch rulesets are unavailable),
#   - label ai-review:passed is present and ai-review:changes is absent,
#   - risk:high PRs carry two independent review comments (marker <!-- ai-review:* -->),
#   - the PR is not a draft and is mergeable.
# Agents never call this script; the deny rule in .claude/settings.json blocks direct `gh pr merge` for them.
set -euo pipefail
pr="$1"
j="$(gh pr view "$pr" --json isDraft,mergeable,labels,statusCheckRollup,comments,headRefOid)"
head_sha="$(jq -r .headRefOid <<<"$j")"
labels="$(jq -r '[.labels[].name] | join(",")' <<<"$j")"
[[ "$(jq -r .isDraft <<<"$j")" == "false" ]] || { echo "refuse: draft"; exit 1; }
[[ "$(jq -r .mergeable <<<"$j")" == "MERGEABLE" ]] || { echo "refuse: not mergeable"; exit 1; }
bad="$(jq -r '[.statusCheckRollup[] | select((.conclusion // .state) as $c | ($c != "SUCCESS" and $c != "SKIPPED" and $c != "NEUTRAL"))] | length' <<<"$j")"
[[ "$bad" == "0" ]] || { echo "refuse: $bad check(s) not green"; exit 1; }
# Branch rulesets are unavailable for private repositories on the free plan, so required checks are enforced here.
required=("build + unit" "integration (postgres 17)" "private-check" "gitleaks" "govulncheck" "harness (hooks + agents)" "conventional PR title" "codeql (go)")
for c in "${required[@]}"; do
  ok="$(jq --arg c "$c" '[.statusCheckRollup[] | select((.name // .context) == $c) | select((.conclusion // .state) == "SUCCESS")] | length' <<<"$j")"
  (( ok >= 1 )) || { echo "refuse: required check missing or not green: $c"; exit 1; }
done
[[ ",$labels," == *",ai-review:passed,"* ]] || { echo "refuse: missing ai-review:passed"; exit 1; }
[[ ",$labels," != *",ai-review:changes,"* ]] || { echo "refuse: ai-review:changes present"; exit 1; }
if [[ ",$labels," == *",risk:high,"* ]]; then
  # Only review markers posted by the trusted maintainer identity count, one per distinct reviewer.
  trusted="${PGAIRLOCK_REVIEW_AUTHOR:-$(gh api user --jq .login)}"
  n="$(jq --arg who "$trusted" '[.comments[] | select(.author.login == $who) | .body
        | capture("^<!-- ai-review:(?<r>codex|second) approve -->")? | .r] | unique | length' <<<"$j")"
  (( n >= 2 )) || { echo "refuse: risk:high needs approvals from two distinct reviewers (have $n)"; exit 1; }
fi
# Bind the merge to the inspected commit: a push after inspection makes GitHub refuse the merge.
gh pr merge "$pr" --squash --delete-branch --match-head-commit "$head_sha"
