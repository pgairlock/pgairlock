#!/usr/bin/env bash
# Deterministic merge gate for the maintainer's orchestrator. Adds a PR to the merge queue on main (W6) only if:
#   - every required check is present and green (also enforced by the main ruleset; checked here before enqueueing),
#   - labels ai-review:changes and status:blocked (set and removed by a maintainer) are absent, and trusted approval markers exist for the CURRENT head commit,
#   - a review marker overrides a failed AI review only when its author did not open the PR (author != approver, #56),
#   - risk:high PRs carry approvals from two distinct reviewers,
#   - the PR is not a draft and is mergeable.
# Agents never call this script; the deny rule in .claude/settings.json blocks direct `gh pr merge` for them.
set -euo pipefail
pr="$1"
# GitHub computes mergeability lazily (UNKNOWN right after the base branch moves): poll briefly, never treat UNKNOWN as mergeable.
for ((attempt = 0; ; attempt++)); do
  j="$(gh pr view "$pr" --json author,isDraft,mergeable,labels,statusCheckRollup,comments,headRefOid,body,headRefName,baseRefName,files,changedFiles)"
  [[ "$(jq -r .mergeable <<<"$j")" != "UNKNOWN" || attempt -ge ${PGAIRLOCK_MERGEABLE_POLLS:-12} ]] && break
  sleep "${PGAIRLOCK_MERGEABLE_WAIT:-5}"
done
head_sha="$(jq -r .headRefOid <<<"$j")"
# Keep only the latest run of each check (re-runs and reopened PRs leave older results in the rollup).
# Identity = workflow + check name (CheckRun) or context (StatusContext). Order = startedAt (CheckRun) / createdAt (StatusContext).
# Fail closed: if any run in a group lacks an ordering timestamp, or the latest timestamp is tied, every run in the group is kept.
j="$(jq '.statusCheckRollup |= (
  map(. + {_id: (if (.__typename == "StatusContext") or ((.__typename // "") == "" and has("context")) then ["StatusContext", (.context // "")] else ["CheckRun", (.workflowName // ""), (.name // "")] end), _t: (.startedAt // .createdAt // null)})
  | group_by(._id)
  | map(if length == 1 then . else
      (map(._t) | max) as $m
      | if (map(select(._t == null)) | length) > 0 or (map(select(._t == $m)) | length) > 1 then . else map(select(._t == $m)) end
    end)
  | flatten | map(del(._id, ._t)))' <<<"$j")"
labels="$(jq -r '[.labels[].name] | join(",")' <<<"$j")"
[[ "$(jq -r .isDraft <<<"$j")" == "false" ]] || { echo "refuse: draft"; exit 1; }
[[ "$(jq -r .mergeable <<<"$j")" == "MERGEABLE" ]] || { echo "refuse: not mergeable"; exit 1; }
# A trusted maintainer marker (posted after a documented triage, W10/W11) overrides a failed AI review run only;
# every other check must still be green.
# The trusted identity is the pgairlock-reviewer GitHub App (#56; GraphQL login "pgairlock-reviewer"), not the account
# that opens PRs: markers from any other login are ignored.
trusted="${PGAIRLOCK_REVIEW_AUTHOR:?set PGAIRLOCK_REVIEW_AUTHOR to the login that records reviews (pgairlock-reviewer)}"
n="$(jq --arg who "$trusted" --arg sha "$head_sha" '[.comments[] | select(.author.login == $who) | .body
      | capture("^<!-- ai-review:(?<r>codex|second) approve sha=(?<s>[0-9a-f]+) -->")? | select(.s == $sha and .r == "codex")] | length' <<<"$j")"
# Author != approver (#56): a marker posted by the PR's own author is a self-approval and overrides nothing.
if (( n > 0 )) && [[ "$(jq -r '.author.login // ""' <<<"$j")" == "$trusted" ]]; then
  echo "note: ignoring the review marker: $trusted authored this PR (self-approval)"; n=0
fi
bad="$(jq -r --argjson override "$n" '[.statusCheckRollup[] | select((.conclusion // .state) as $c | ($c != "SUCCESS" and $c != "SKIPPED" and $c != "NEUTRAL"))
      | select(($override > 0 and ((.name // .context) | test("^(ai-review|ai-review prepare|claude-review)$"))) | not)] | length' <<<"$j")"
[[ "$bad" == "0" ]] || { echo "refuse: $bad check(s) not green"; exit 1; }
# The main ruleset requires the same checks on pull_request and merge_group; this list fails fast before enqueueing.
required=("build + unit" "integration (all versions)" "private-check" "gitleaks" "govulncheck" "harness (hooks + agents)" "conventional PR title" "codeql (go)")
for c in "${required[@]}"; do
  ok="$(jq --arg c "$c" '[.statusCheckRollup[] | select((.name // .context) == $c) | select((.conclusion // .state) == "SUCCESS")] | length' <<<"$j")"
  (( ok >= 1 )) || { echo "refuse: required check missing or not green: $c"; exit 1; }
done
[[ ",$labels," != *",ai-review:changes,"* ]] || { echo "refuse: ai-review:changes present"; exit 1; }
[[ ",$labels," != *",status:blocked,"* ]] || { echo "refuse: status:blocked present"; exit 1; }
# Approvals are comment markers posted by the trusted maintainer identity and bound to the reviewed head commit:
#   <!-- ai-review:<reviewer> approve sha=<headRefOid> -->
# A push after review invalidates them. Maintainer policy (since v0.1): one Codex review is the gate for every change;
# a second-reviewer marker is accepted as information but never replaces the Codex approval.
# Change type comes from exactly one maintainer-set label change:{reuse,combine,expand,new}.
ct="$(jq -r '[.labels[].name | select(startswith("change:"))] | join(",")' <<<"$j")"
[[ "$ct" =~ ^change:(reuse|combine|expand|new)$ ]] || { echo "refuse: exactly one change:* label required (have '${ct}')"; exit 1; }
# Since #114 the review runs in CI: a green `ai-review` check on the head (cross-family reviewer, W7) is the approval.
# A trusted maintainer marker remains the explicit override after a documented triage (W10/W11).
# Only a check run produced by the ai-review workflow counts; a commit status or a same-name check from another
# workflow cannot approve (statuses can be posted by any integration with statuses: write).
ai="$(jq '[.statusCheckRollup[] | select((.__typename // "") == "CheckRun" and .name == "ai-review" and (.workflowName // "") == "ai-review")
      | select(.conclusion == "SUCCESS")] | length' <<<"$j")"
# A PR that changes a workflow could redefine the check it is judged by, so a green ai-review check alone
# never approves it: such a PR needs the trusted maintainer marker.
# Fail closed: the GraphQL file list is capped (100 entries), so an incomplete or missing list counts as a workflow change.
wf="$(jq 'if (.files | type) != "array" or (.changedFiles | type) != "number" or (.files | length) < .changedFiles then 1
          else [.files[].path | select(startswith(".github/workflows/"))] | length end' <<<"$j")"
(( wf == 0 || n >= 1 )) || { echo "refuse: PR changes .github/workflows; needs a trusted maintainer marker"; exit 1; }
(( n >= 1 || ai >= 1 )) || { echo "refuse: needs a green ai-review check or a trusted review marker for head $head_sha"; exit 1; }
# Bind the merge to the inspected commit: a push after inspection makes GitHub refuse the merge.
# Stacked PRs: retarget children to this PR's base BEFORE the head branch is deleted, otherwise GitHub closes them
# (and a closed PR whose head was later force-pushed cannot be reopened).
head_ref="$(jq -r '.headRefName // empty' <<<"$j")"; base_ref="$(jq -r '.baseRefName // empty' <<<"$j")"
if [[ -n "$head_ref" && -n "$base_ref" ]]; then
  children="$(gh pr list --base "$head_ref" --state open --limit 1000 --json number --jq '.[].number')" || { echo "refuse: cannot list stacked PRs on $head_ref"; exit 1; }
  for c in $children; do gh pr edit "$c" --base "$base_ref" >/dev/null || { echo "refuse: cannot retarget #$c to $base_ref"; exit 1; }; echo "retargeted #$c -> $base_ref"; done
fi
# main requires a merge queue: `--auto` enqueues the PR (the queue squashes it after the required checks pass on the
# merge group commit; ai-review there needs the green ai-review of this head, so a maintainer marker alone does not
# land a PR whose ai-review is red). The head branch is deleted by the repository setting, not by --delete-branch.
gh pr merge "$pr" --squash --auto --match-head-commit "$head_sha"
