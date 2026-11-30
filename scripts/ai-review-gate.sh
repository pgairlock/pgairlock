#!/usr/bin/env bash
# AI review gate (spec .ai/specs/2026-11-29-delivery-workflow.md, W6/W7/W9/W10). The verdict is computed here, never by
# the model. On pull_request it judges the reviewer's output; in the merge queue (merge_group) it only checks evidence.
#   family   <login>                 print claude|codex|unknown for a PR author login
#   review   <output.json> <head> [<history.json> <resolvers>]
#                                    reviewer JSON: fail if it does not match .ai/review-output.schema.json (all
#                                    required fields, no unknown property), is not for <head>, or a blocker has file+line
#                                    (a located blocker is P1 when its priority is "P1", otherwise P0)
#   codex    <reviews.json> <head> [issue-comments.json [<history.json> <resolvers>]]
#                                    PR reviews array (inline comment bodies appended to .body): no Codex Connector
#                                    review of <head> may carry a P0/P1 badge. Two signals: the latest review of <head>
#                                    passes with content, no error text and state APPROVED or COMMENTED; the connector's
#                                    latest issue comment with a codex-review-state:v1 line (Codex posts no review when it
#                                    finds nothing) passes when code_review is completed for <head> with
#                                    has_unresolved_findings false, or true while every Codex inline comment (.inline)
#                                    on the PR, on any commit (Codex carries unresolved threads across pushes), has a
#                                    P2/P3 badge (only P0/P1 block, W9; no badge = unknown = fail).
#                                    With both, the newer one decides; same or unknown times need both to pass
#   evidence <runs.json> <head> [current-run-id]
#                                    {check_runs, workflow_runs} for <head>: the latest ai-review check run from a
#                                    pull_request(_review) run of .github/workflows/ai-review.yml must have succeeded
#   resolved <threads.json> <resolvers>
#                                    print a JSON array of the review comment ids in threads that are resolved AND whose
#                                    resolver login is in the comma-separated <resolvers> list (the maintainers, from the
#                                    AI_REVIEW_RESOLVERS repo variable). Bots and PR authors are never trusted resolvers
#                                    unless listed; an empty list trusts nobody (fail closed). <threads.json> is the
#                                    slurped GraphQL reviewThreads pages. The workflow drops these comments from .inline.
#   diff     <file>                  fail on an empty diff
#   merge-group <group.json>         merge queue (W6/W7), no model call: {event, compare, refs, pulls, evidence} where
#                                    event = merge_group {head_sha, base_sha, head_ref, base_ref}; compare = the compare
#                                    API for base_sha...head_sha; refs = the gh-readonly-queue/<base>/ refs; pulls and
#                                    evidence are keyed by PR number. The group must be a linear chain of squash commits
#                                    from base_sha to head_sha, each commit the tip of exactly one queue ref
#                                    pr-<N>-<sha> (the head commit's ref is head_ref); every such PR must be open against
#                                    <base> and pass `evidence` for its current head SHA. Anything else fails closed
# Round limit (W10), for `review` and `codex` when <history.json> is given: round N = the number of distinct head SHAs
# of the PR that got a completed review (Claude: a successful claude-review job; Codex: a connector review or a completed
# state comment), counting the current head. Rounds 1-3 behave as above. From round 4 on, P0/P1 findings still fail and
# the gate prints "round N of 3: escalate to the maintainer"; only P1 findings (never P0) can then be accepted, and only
# by the label ai-review:round-limit whose latest labeled/unlabeled event is "labeled" by a login in <resolvers> (the
# AI_REVIEW_RESOLVERS variable) at or after the first ai-review run on the current head. An older label is stale.
# <history.json> = {pr, head_repo, head_ref, workflow_runs (ai-review.yml runs of the head branch), check_runs
# (claude-review check runs on those heads), events (the PR's issue events)}. Without it the round is 1.
# Exit codes: 0 pass, 1 fail, 2 usage.
set -uo pipefail
codex_bot='chatgpt-codex-connector[bot]'
schema="$(cd "$(dirname "$0")/.." && pwd)/.ai/review-output.schema.json"
die() { echo "ai-review: $*"; exit 1; }
json() { [[ -s "$1" ]] || die "review output missing or empty"; jq -e . "$1" >/dev/null 2>&1 || die "review output invalid: not JSON"; }
# latest($sha; $cur) on {check_runs, workflow_runs}: status or conclusion of the latest ai-review check run for $sha.
# Trust a check run only through its check suite's workflow run: this workflow file, a PR event, the same head;
# the workflow run $cur (the current one) is excluded.
evidence_jq='def latest($sha; $cur):
  if (.check_runs | type) != "array" or (.workflow_runs | type) != "array" then "invalid" else
  (.workflow_runs | map(select(.path == ".github/workflows/ai-review.yml" and .name == "ai-review"
    and (.event | IN("pull_request", "pull_request_review")) and .head_sha == $sha and (.id | tostring) != $cur)
    | {key: (.check_suite_id | tostring), value: true}) | from_entries) as $trusted
  | [.check_runs[] | select(.name == "ai-review" and .app.slug == "github-actions" and .head_sha == $sha
      and $trusted[(.check_suite.id | tostring)] == true)]
  | sort_by(.id) | last
  | if . == null then "none" elif .status != "completed" then .status else .conclusion // "none" end end;'
round_limit=3 round_label='ai-review:round-limit'
# history_jq on <history.json> with $head and $who: {round, label: {ok, why, by}}. Runs count only from this workflow
# file on a PR event for this PR (pull_requests for same-repo PRs, head repo + branch for forks).
history_jq='def pr_run($h): (.path == ".github/workflows/ai-review.yml") and (.name == "ai-review")
    and (.event | IN("pull_request", "pull_request_review"))
    and (any(.pull_requests[]?; .number == $h.pr) or (.head_repository.full_name? == $h.head_repo and .head_branch == $h.head_ref));
  def first_seen($h; $sha): [$h.workflow_runs[] | select(pr_run($h) and .head_sha == $sha) | .created_at | strings] | min;
  def round_label($h; $sha; $who): ($who | split(",") | map(gsub("^\\s+|\\s+$"; "")) | map(select(. != ""))) as $ok
    | ([$h.events[] | select((.event | IN("labeled", "unlabeled")) and .label.name? == "'"$round_label"'")]
       | sort_by(.created_at, .id) | last) as $e | first_seen($h; $sha) as $seen
    | if $e == null or $e.event != "labeled" then {ok: false, why: "label not set"}
      elif ($ok | index($e.actor.login? // "")) == null then {ok: false, why: "label set by \($e.actor.login? // "unknown"), who is not in AI_REVIEW_RESOLVERS"}
      elif $seen == null or ($e.created_at | type) != "string" or $e.created_at < $seen then {ok: false, why: "label is stale: set before the first review of this head; remove it and add it again"}
      else {ok: true, by: $e.actor.login} end;
  def valid($h): ($h | type) == "object" and ($h.pr | type) == "number" and ($h.workflow_runs | type) == "array"
    and ($h.check_runs | type) == "array" and ($h.events | type) == "array";'
# round_gate <p0 count> <p1 count> <message>: fail with <message> unless round >= 4, there is no P0 and the label is
# valid (see above); the caller checks that the rest passes with P1 accepted. Uses $round and $label_ok/$label_why/$label_by.
round_gate() {
  local p0="$1" p1="$2" msg="$3"
  (( round > round_limit )) || die "$msg (round $round of $round_limit)"
  echo "ai-review: round $round of $round_limit: escalate to the maintainer"
  (( p0 == 0 )) || die "$msg; round $round of $round_limit: escalate to the maintainer (P0 findings are never accepted by the round limit)"
  [[ "$label_ok" == true ]] || die "$msg; round $round of $round_limit: escalate to the maintainer: a resolver in AI_REVIEW_RESOLVERS may accept the remaining P1 findings with the label $round_label ($label_why)"
  echo "ai-review: round $round of $round_limit: $p1 P1 finding(s) accepted by $label_by with the label $round_label"
}
# history <history.json> <head> <resolvers> <claude|codex> [codex rounds]: sets round, label_ok, label_why, label_by.
history() {
  json "$1"
  local r
  r="$(jq -r --arg head "$2" --arg who "$3" --arg kind "$4" --argjson cx "${5:-0}" "$history_jq"'
    . as $h | if valid($h) | not then "invalid" else
    (if $kind == "claude" then
       ($h.workflow_runs | map(select(pr_run($h) and .event == "pull_request")
         | {key: (.check_suite_id | tostring), value: .head_sha}) | from_entries) as $t
       | [$h.check_runs[] | select(.name == "claude-review" and .app.slug? == "github-actions" and .status == "completed"
           and .conclusion == "success" and $t[(.check_suite.id? | tostring)] == .head_sha) | .head_sha] + [$head] | unique | length
     else $cx end) as $round | round_label($h; $head; $who) as $l
    | "\($round)\t\($l.ok)\t\($l.by // "-")\t\($l.why // "-")" end' "$1")" || die "review history malformed"
  [[ "$r" != invalid ]] || die "review history malformed"
  IFS=$'\t' read -r round label_ok label_by label_why <<<"$r"
  [[ "$round" =~ ^[1-9][0-9]*$ ]] || die "review history malformed"
}
round=1 label_ok=false label_by=- label_why='no review history'

case "${1:-}" in
  family)
    [[ $# -eq 2 ]] || exit 2
    if [[ "$2" =~ ^pgairlock-claude-[a-z0-9-]+\[bot\]$ ]]; then echo claude
    elif [[ "$2" =~ ^pgairlock-codex-[a-z0-9-]+\[bot\]$ ]]; then echo codex
    else echo unknown; fi ;;
  review)
    [[ $# -eq 3 || $# -eq 5 ]] || exit 2
    json "$2"
    jq -e . "$schema" >/dev/null 2>&1 || die "review schema missing or invalid: $schema"
    # Required fields and allowed properties come from the schema file; value types are checked here.
    jq -e --slurpfile s "$schema" '
      $s[0] as $top | $top.properties.findings.items as $it
      | def shape($o): type == "object" and (keys - ($o.properties | keys) == []) and ($o.required - keys == []);
      def str: type == "string";
      def loc: . == null or (type == "number" and . == floor and . >= 1);
      shape($top) and (.reviewed_sha | str) and (.state | IN($top.properties.state.enum[]))
      and (.findings | type == "array") and all(.findings[];
        shape($it) and (.id | str) and (.rule | str) and (.problem | str) and (.scenario | str) and (.fix | str)
        and (.severity | IN($it.properties.severity.enum[])) and (.file == null or (.file | str)) and (.line_start | loc)
        and ((has("priority") | not) or (.priority | IN($it.properties.priority.enum[]))))
    ' "$2" >/dev/null || die "review output invalid: does not match .ai/review-output.schema.json"
    sha="$(jq -r .reviewed_sha "$2")"; [[ "$sha" == "$3" ]] || die "review output is for $sha, head is $3"
    jq -r '.findings[] | "\(.severity)\(if .severity == "blocker" then " " + (.priority // "P0") else "" end) \(.id) \(.file // "-"):\(.line_start // "-") \(.problem)"' "$2"
    # W9: only a blocker with a file:line and a failure scenario fails; any other blocker counts as a major.
    # A located blocker is P1 only when the reviewer marked it so; a missing priority is P0 (fail closed).
    read -r p0 p1 < <(jq -r '[.findings[] | select(.severity == "blocker" and (.file // "") != "" and .line_start != null and .scenario != "")]
      | "\(map(select(.priority != "P1")) | length) \(map(select(.priority == "P1")) | length)"' "$2")
    [[ "$p0" =~ ^[0-9]+$ && "$p1" =~ ^[0-9]+$ ]] || die "review output invalid"
    if (( p0 + p1 == 0 )); then echo "ai-review: no blocker with a location on $3"; exit 0; fi
    [[ $# -eq 5 ]] && history "$4" "$3" "$5" claude
    # W10: from round 4 on, located P1 blockers pass only with a resolver's label; P0 never.
    round_gate "$p0" "$p1" "$((p0 + p1)) blocker(s) with a location ($p0 P0, $p1 P1)"
    echo "ai-review: no unaccepted blocker on $3" ;;
  codex)
    [[ $# -eq 3 || $# -eq 4 || $# -eq 6 ]] || exit 2
    json "$2"
    comments="${4:-}"
    if [[ -n "$comments" ]]; then json "$comments"
    else comments="$(mktemp)"; trap 'rm -f "$comments"' EXIT; echo '[]' > "$comments"; fi
    # outcome <accept P1: true|false>: pass, none, "P0 findings"/"P1 findings" (on the head) or "unresolved P0|P1
    # findings on the PR" (state comment path), or another failure. With true, P1 badges count like P2 (W10).
    reviews="$2" head="$3"
    outcome() { jq -r --arg bot "$codex_bot" --arg sha "$head" --argjson accept "$1" --slurpfile ic "$comments" '
      def blocking: if $accept then "badge/P0-|\\[P0 Badge\\]" else "badge/P[01]-|\\[P[01] Badge\\]" end;
      def p0: test("badge/P0-|\\[P0 Badge\\]");
      def review_outcome: if length == 0 then {o: "none"} else last
        | {t: .submitted_at, o: (
            if (.body | test("\\S") | not) then "no review content"
            elif (.body | test("could ?n.?o?t complete|unable to (complete|review)|something went wrong|encountered an error|usage limit|rate limit"; "i"))
              then "review did not complete"
            elif (.state | IN("APPROVED", "COMMENTED")) then "pass"
            else "state \(.state // "missing")" end)} end;
      def badged: test("badge/P[0-3]-|\\[P[0-3] Badge\\]");
      def state_outcome($all): [.[] | select(.user.login? == $bot and ((.body // "") | contains("<!-- codex-review-state:v1 ")))]
        | sort_by(.updated_at, .id) | last
        | if . == null then {o: "none"} else .updated_at as $t
            | (.body | capture("<!-- codex-review-state:v1 (?<j>.*?) -->"; "s").j | (fromjson? // "malformed")) as $st
            | {t: $t, o: (
                if ($st | type) != "object" or ($st.code_review | type) != "object" then "state comment malformed"
                elif $st.code_review.commit_sha != $sha then "none"
                elif $st.code_review.status != "completed" then "state comment status \($st.code_review.status // "missing")"
                elif $st.code_review.has_unresolved_findings == false then "pass"
                elif $st.code_review.has_unresolved_findings != true then "state comment has_unresolved_findings missing"
                else [$all[] | select(.user.login? == $bot) | .inline[]? | tostring] as $f
                  | if $f == [] then "state comment has unresolved findings, no Codex inline comment on the PR"
                    elif any($f[]; test(blocking)) then (if any($f[]; p0) then "unresolved P0 findings on the PR" else "unresolved P1 findings on the PR" end)
                    elif all($f[]; badged) then "pass"
                    else "state comment has unresolved findings of unknown severity (no P badge)" end end)} end;
      if type != "array" or ($ic[0] | type) != "array" then "invalid" else . as $all |
      [.[] | select(.user.login? == $bot and .commit_id? == $sha) | .body = (.body // "")] | sort_by(.submitted_at // "", .id)
      | [.[] | [.body, (.inline[]? | tostring)] | join("\n")] as $texts
      | if any($texts[]; test(blocking)) then (if any($texts[]; p0) then "P0 findings" else "P1 findings" end)
        else review_outcome as $rv | ($ic[0] | state_outcome($all)) as $so
          | if $rv.o == "none" then $so.o
            elif $so.o == "none" then $rv.o
            elif ($rv.t | type) != "string" or ($so.t | type) != "string" or $rv.t == $so.t
              then (if $rv.o != "pass" then $rv.o else $so.o end)
            elif $rv.t > $so.t then $rv.o else $so.o end end end' "$reviews"; }
    r="$(outcome false)"
    case "$r" in
      pass) echo "ai-review: Codex review of $3 has no P0/P1 finding" ;;
      none) die "waiting for Codex review on $3" ;;
      "P0 findings"|"P1 findings"|"unresolved P0 findings on the PR"|"unresolved P1 findings on the PR")
        if [[ $# -eq 6 ]]; then
          # Rounds: distinct heads with a connector review or a completed connector state comment, plus this head.
          cx="$(jq -r --arg bot "$codex_bot" --arg sha "$3" --slurpfile ic "$comments" '
            [.[] | select(.user.login? == $bot) | .commit_id? | strings]
            + [$ic[0][] | select(.user.login? == $bot) | (.body // "") | (capture("<!-- codex-review-state:v1 (?<j>.*?) -->"; "s")? | .j)
               | fromjson? | objects | .code_review | objects | select(.status == "completed") | .commit_sha | strings]
            + [$sha] | unique | length' "$2")" || die "Codex reviews malformed"
          history "$5" "$3" "$6" codex "$cx"
        fi
        p0=0; [[ "$r" == *P0* ]] && p0=1
        round_gate "$p0" 1 "Codex review of $3 does not pass: $r"
        r2="$(outcome true)"
        [[ "$r2" == pass ]] || die "Codex review of $3 does not pass with the P1 findings accepted: $r2"
        echo "ai-review: Codex review of $3 has no P0 finding; P1 findings accepted by a maintainer" ;;
      *) die "Codex review of $3 does not pass: $r" ;;
    esac ;;
  resolved)
    [[ $# -eq 3 ]] || exit 2
    json "$2"
    jq -c --arg who "$3" '($who | split(",") | map(gsub("^\\s+|\\s+$"; "")) | map(select(. != ""))) as $ok
      | [.[] | .data.repository.pullRequest.reviewThreads.nodes[]?
         | select(.isResolved == true and ((.resolvedBy.login? // "") as $l | $ok | index($l)) != null)
         | .comments.nodes[]?.databaseId | select(type == "number")] | unique' "$2" || die "threads JSON malformed" ;;
  evidence)
    [[ $# -eq 3 || $# -eq 4 ]] || exit 2
    json "$2"
    c="$(jq -r --arg sha "$3" --arg cur "${4:-}" "$evidence_jq"' latest($sha; $cur)' "$2")"
    [[ "$c" == success ]] || die "no successful ai-review for $3 (latest: $c)"
    echo "ai-review: latest ai-review for $3 succeeded" ;;
  diff)
    [[ $# -eq 2 ]] || exit 2
    if ! grep -q '[^[:space:]]' "$2" 2>/dev/null; then die "empty diff or failed diff fetch"; fi ;;
  merge-group)
    [[ $# -eq 2 ]] || exit 2
    json "$2"
    # Prints "ok <pr> <head>" per PR in the group, or a single "fail <reason>" line.
    r="$(jq -r "$evidence_jq"'
      def hex40: type == "string" and test("^[0-9a-f]{40}$");
      .event as $e | .compare as $c | .refs as $_refs | .pulls as $pulls | .evidence as $ev
      | if (.refs | type) != "array" or (.pulls | type) != "object" or (.evidence | type) != "object"
          or ($e | type) != "object" or ($c | type) != "object" or ($c.commits | type) != "array"
        then "fail input malformed" else
      ($e.head_ref | if type == "string" then (capture("^refs/heads/gh-readonly-queue/(?<b>[A-Za-z0-9._/-]+)/pr-(?<n>[1-9][0-9]*)-[0-9a-f]{40}$"))? // null else null end) as $hr
      | if ($e.head_sha | hex40 | not) or ($e.base_sha | hex40 | not) or $hr == null then "fail merge_group event malformed"
        elif $e.base_ref != "refs/heads/\($hr.b)" then "fail base_ref \($e.base_ref) does not match head_ref"
        elif $c.status != "ahead" or $c.behind_by != 0 or $c.total_commits != ($c.commits | length)
          or ($c.commits | length) == 0 or ($c.commits | length) > 100 then "fail compare of base...head is not a short fast-forward"
        elif ([range(0; $c.commits | length) as $i | $c.commits[$i]
              | (.sha | hex40) and ((.parents | type) == "array") and ((.parents | length) == 1)
                and .parents[0].sha == (if $i == 0 then $e.base_sha else $c.commits[$i - 1].sha end)] | all | not)
          or $c.commits[-1].sha != $e.head_sha then "fail group is not a linear chain of squash commits from base_sha to head_sha"
        else
          ("refs/heads/gh-readonly-queue/\($hr.b)/") as $pre
          | [$c.commits[] | .sha as $s
              | [$_refs[] | select((.object.sha? == $s) and ((.ref? // "") | startswith($pre)))]
              | if length != 1 then {err: "commit \($s) is the tip of \(length) queue refs, want 1"}
                else .[0].ref as $ref | (($ref | capture("^refs/heads/gh-readonly-queue/.+/pr-(?<n>[1-9][0-9]*)-[0-9a-f]{40}$"))? // null) as $m
                  | if $m == null then {err: "queue ref \($ref) malformed"} else {sha: $s, ref: $ref, n: $m.n} end end] as $g
          | if any($g[]; has("err")) then "fail \([$g[] | select(has("err")) | .err][0])"
            elif $g[-1].ref != $e.head_ref then "fail head_ref \($e.head_ref) does not point at head_sha"
            elif ($g | map(.n) | unique | length) != ($g | length) then "fail a PR appears twice in the group"
            else [$g[] | .n as $n | $pulls[$n] as $p
                | if ($p | type) != "object" or ($p.number | tostring) != $n then "fail PR #\($n): details missing"
                  elif $p.state != "open" then "fail PR #\($n) is \($p.state)"
                  elif $p.base.ref != $hr.b then "fail PR #\($n) targets \($p.base.ref), not \($hr.b)"
                  elif ($p.head.sha | hex40 | not) then "fail PR #\($n): head SHA malformed"
                  else $p.head.sha as $h | ($ev[$n] | if type == "object" then latest($h; "") else "missing" end) as $l
                    | if $l == "success" then "ok \($n) \($h)" else "fail PR #\($n) head \($h): no successful ai-review (latest: \($l))" end end]
              | (map(select(startswith("fail"))) | if length > 0 then .[0] else empty end) // .[] end end end
    ' "$2")" \
      || die "merge group input malformed"
    [[ -n "$r" ]] || die "merge group: no PR found"
    if grep -qv '^ok ' <<<"$r"; then die "merge group: $(grep -v '^ok ' <<<"$r" | head -1 | sed 's/^fail //')"; fi
    while read -r _ n h; do echo "ai-review: PR #$n head $h has a successful ai-review"; done <<<"$r"
    echo "ai-review: every PR in merge group $(jq -r .event.head_sha "$2") has ai-review evidence" ;;
  *) echo "usage: $0 family|review|codex|evidence|diff|merge-group ..." >&2; exit 2 ;;
esac
