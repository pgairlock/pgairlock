#!/usr/bin/env bash
# Deterministic merge gate for the maintainer's orchestrator. Merges a PR only if:
#   - all required checks are green,
#   - label ai-review:passed is present and ai-review:changes is absent,
#   - risk:high PRs carry two independent review comments (marker <!-- ai-review:* -->),
#   - the PR is not a draft and is mergeable.
# Agents never call this script; the deny rule in .claude/settings.json blocks direct `gh pr merge` for them.
set -euo pipefail
pr="$1"
j="$(gh pr view "$pr" --json isDraft,mergeable,labels,statusCheckRollup,comments)"
labels="$(jq -r '[.labels[].name] | join(",")' <<<"$j")"
[[ "$(jq -r .isDraft <<<"$j")" == "false" ]] || { echo "refuse: draft"; exit 1; }
[[ "$(jq -r .mergeable <<<"$j")" == "MERGEABLE" ]] || { echo "refuse: not mergeable"; exit 1; }
bad="$(jq -r '[.statusCheckRollup[] | select((.conclusion // .state) as $c | ($c != "SUCCESS" and $c != "SKIPPED" and $c != "NEUTRAL"))] | length' <<<"$j")"
[[ "$bad" == "0" ]] || { echo "refuse: $bad check(s) not green"; exit 1; }
[[ ",$labels," == *",ai-review:passed,"* ]] || { echo "refuse: missing ai-review:passed"; exit 1; }
[[ ",$labels," != *",ai-review:changes,"* ]] || { echo "refuse: ai-review:changes present"; exit 1; }
if [[ ",$labels," == *",risk:high,"* ]]; then
  n="$(jq '[.comments[].body | select(test("<!-- ai-review:(codex|second) approve -->"))] | length' <<<"$j")"
  (( n >= 2 )) || { echo "refuse: risk:high needs two independent approvals (have $n)"; exit 1; }
fi
gh pr merge "$pr" --squash --delete-branch
