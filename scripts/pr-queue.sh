#!/usr/bin/env bash
# Read-only "whose move" report for open pull requests. It never merges, labels or comments.
#
# State is computed from the API for the CURRENT head commit of each PR (latest run of each check on that commit,
# unresolved review threads, mergeability, merge queue), not from status labels or comments, so it cannot go stale.
# The only label it reads is status:blocked, which a maintainer sets and removes; scripts/merge-pr.sh refuses it.
#
# Usage: scripts/pr-queue.sh [--json] [owner/repo]
#   default output: one tab-separated line per PR: number, head (7 chars), age in hours, next owner, reason
#   next owner is one of: maintainer, author, ci, queue
set -euo pipefail
json=false
[[ "${1:-}" == "--json" ]] && { json=true; shift; }
repo="${1:-$(gh repo view --json nameWithOwner --jq .nameWithOwner)}"
owner="${repo%%/*}" name="${repo#*/}"
# shellcheck disable=SC2016 # GraphQL variables, not shell expansions.
query='query($o:String!,$n:String!){repository(owner:$o,name:$n){pullRequests(states:OPEN,first:50,orderBy:{field:CREATED_AT,direction:ASC}){nodes{
  number title isDraft createdAt mergeable isInMergeQueue headRefOid author{login}
  labels(first:50){nodes{name}}
  reviewThreads(first:100){nodes{isResolved}}
  commits(last:1){nodes{commit{oid statusCheckRollup{contexts(first:100){nodes{
    __typename ... on CheckRun{name status conclusion startedAt} ... on StatusContext{context state createdAt}}}}}}}}}}}'
raw="$(gh api graphql -f query="$query" -F o="$owner" -F n="$name")"
now="${PGAIRLOCK_NOW:-$(date -u +%s)}"

report="$(jq --argjson now "$now" '
  def ok: IN("SUCCESS", "SKIPPED", "NEUTRAL");
  [.data.repository.pullRequests.nodes[] |
    (.commits.nodes[0].commit // {}) as $c
    # A CheckRun with a conclusion is done even if the API still reports it IN_PROGRESS (seen on #211).
    # Checks on another commit than the head do not count (fail closed: no rollup for the head = pending).
    | (if ($c.oid // "") == .headRefOid then ($c.statusCheckRollup.contexts.nodes // []) else [] end) as $ctx
    | ($ctx | map(if .__typename == "StatusContext"
          then {n: .context, done: (.state != "PENDING" and .state != "EXPECTED"), c: .state, t: (.createdAt // "")}
          else {n: .name, done: (.status == "COMPLETED" or (.conclusion // "") != ""), c: (.conclusion // ""), t: (.startedAt // "")} end)
        | group_by(.n) | map(max_by(.t))) as $checks
    | ($checks | map(select(.done and (.c | ok | not))) | map(.n)) as $red
    | ($checks | map(select(.done | not)) | map(.n)) as $pending
    | ([.reviewThreads.nodes[] | select(.isResolved | not)] | length) as $open
    | ([.labels.nodes[].name]) as $labels
    | (if ($labels | index("status:blocked")) then {next: "maintainer", why: "status:blocked is set; only a maintainer removes it"}
       elif .isDraft then {next: "author", why: "draft"}
       elif .isInMergeQueue then {next: "queue", why: "in the merge queue"}
       elif .mergeable == "CONFLICTING" then {next: "author", why: "conflicts with main: rebase"}
       elif ($red | map(select(. != "ai-review")) | length) > 0 then {next: "author", why: ("red: " + ($red | map(select(. != "ai-review")) | join(", ")))}
       elif ($pending | length) > 0 then {next: "ci", why: ("running: " + ($pending | join(", ")))}
       elif ($checks | length) == 0 then {next: "ci", why: "no checks on the head commit yet"}
       elif ($red | index("ai-review")) then {next: "author", why: ("ai-review red" + (if $open > 0 then ", \($open) unresolved thread(s)" else "" end) + ": fix or ask a maintainer to triage")}
       elif $open > 0 then {next: "author", why: "\($open) unresolved review thread(s)"}
       elif .mergeable != "MERGEABLE" then {next: "ci", why: "mergeability not computed yet (\(.mergeable))"}
       else {next: "maintainer", why: "all checks green on the head: enqueue"} end) as $s
    | {number, title, author: (.author.login // ""), head: .headRefOid, age_h: (($now - (.createdAt | fromdateiso8601)) / 3600 | floor),
       next: $s.next, why: $s.why, red: $red, pending: $pending, unresolved: $open, labels: $labels}]' <<<"$raw")"

if $json; then echo "$report"; else jq -r '.[] | [("#" + (.number | tostring)), .head[0:7], "\(.age_h)h", .next, .why] | @tsv' <<<"$report"; fi
