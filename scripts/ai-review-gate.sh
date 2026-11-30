#!/usr/bin/env bash
# AI review gate (spec .ai/specs/2026-11-29-delivery-workflow.md, W6/W7/W9). The verdict is computed here, never by the model.
# On pull_request it judges the reviewer's output; in the merge queue (merge_group) it only checks recorded evidence.
#   family   <login>                 print claude|codex|unknown for a PR author login
#   review   <output.json> <head>    reviewer JSON: fail if it does not match .ai/review-output.schema.json (all
#                                    required fields, no unknown property), is not for <head>, or a blocker has file+line
#   codex    <reviews.json> <head> [issue-comments.json]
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

case "${1:-}" in
  family)
    [[ $# -eq 2 ]] || exit 2
    if [[ "$2" =~ ^pgairlock-claude-[a-z0-9-]+\[bot\]$ ]]; then echo claude
    elif [[ "$2" =~ ^pgairlock-codex-[a-z0-9-]+\[bot\]$ ]]; then echo codex
    else echo unknown; fi ;;
  review)
    [[ $# -eq 3 ]] || exit 2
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
        and (.severity | IN($it.properties.severity.enum[])) and (.file == null or (.file | str)) and (.line_start | loc))
    ' "$2" >/dev/null || die "review output invalid: does not match .ai/review-output.schema.json"
    sha="$(jq -r .reviewed_sha "$2")"; [[ "$sha" == "$3" ]] || die "review output is for $sha, head is $3"
    jq -r '.findings[] | "\(.severity) \(.id) \(.file // "-"):\(.line_start // "-") \(.problem)"' "$2"
    # W9: only a blocker with a file:line and a failure scenario fails; any other blocker counts as a major.
    n="$(jq '[.findings[] | select(.severity == "blocker" and (.file // "") != "" and .line_start != null and .scenario != "")] | length' "$2")"
    (( n == 0 )) || die "$n blocker(s) with a location"
    echo "ai-review: no blocker with a location on $3" ;;
  codex)
    [[ $# -eq 3 || $# -eq 4 ]] || exit 2
    json "$2"
    comments="${4:-}"
    if [[ -n "$comments" ]]; then json "$comments"
    else comments="$(mktemp)"; trap 'rm -f "$comments"' EXIT; echo '[]' > "$comments"; fi
    r="$(jq -r --arg bot "$codex_bot" --arg sha "$3" --slurpfile ic "$comments" '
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
                    elif any($f[]; test("badge/P[01]-|\\[P[01] Badge\\]")) then "unresolved P0/P1 findings on the PR"
                    elif all($f[]; badged) then "pass"
                    else "state comment has unresolved findings of unknown severity (no P badge)" end end)} end;
      if type != "array" or ($ic[0] | type) != "array" then "invalid" else . as $all |
      [.[] | select(.user.login? == $bot and .commit_id? == $sha) | .body = (.body // "")] | sort_by(.submitted_at // "", .id)
      | if any(.[]; [.body, (.inline[]? | tostring)] | join("\n") | test("badge/P[01]-|\\[P[01] Badge\\]")) then "P0/P1 findings"
        else review_outcome as $rv | ($ic[0] | state_outcome($all)) as $so
          | if $rv.o == "none" then $so.o
            elif $so.o == "none" then $rv.o
            elif ($rv.t | type) != "string" or ($so.t | type) != "string" or $rv.t == $so.t
              then (if $rv.o != "pass" then $rv.o else $so.o end)
            elif $rv.t > $so.t then $rv.o else $so.o end end end' "$2")"
    case "$r" in
      pass) echo "ai-review: Codex review of $3 has no P0/P1 finding" ;;
      none) die "waiting for Codex review on $3" ;;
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
