#!/usr/bin/env bash
# AI review gate (spec .ai/specs/2026-11-29-delivery-workflow.md, W7/W9). The verdict is computed here, never by the model.
#   family   <login>                 print claude|codex|unknown for a PR author login
#   review   <output.json> <head>    reviewer JSON: fail if invalid, not for <head>, or a blocker has file+line
#   codex    <reviews.json> <head>   PR reviews array (inline comment bodies appended to .body): the latest Codex
#                                    Connector review of <head> must be APPROVED, or COMMENTED with no P0/P1 badge
#   evidence <runs.json> <head> [current-run-id]
#                                    {check_runs, workflow_runs} for <head>: the latest ai-review check run from a
#                                    pull_request(_review) run of .github/workflows/ai-review.yml must have succeeded
#   diff     <file>                  fail on an empty diff
# Exit codes: 0 pass, 1 fail, 2 usage.
set -uo pipefail
codex_bot='chatgpt-codex-connector[bot]'
die() { echo "ai-review: $*"; exit 1; }
json() { [[ -s "$1" ]] || die "review output missing or empty"; jq -e . "$1" >/dev/null 2>&1 || die "review output invalid: not JSON"; }

case "${1:-}" in
  family)
    [[ $# -eq 2 ]] || exit 2
    if [[ "$2" =~ ^pgairlock-claude-[a-z0-9-]+\[bot\]$ ]]; then echo claude
    elif [[ "$2" =~ ^pgairlock-codex-[a-z0-9-]+\[bot\]$ ]]; then echo codex
    else echo unknown; fi ;;
  review)
    [[ $# -eq 3 ]] || exit 2
    json "$2"
    jq -e '
      def str: type == "string";
      def loc: . == null or (type == "number" and . == floor and . >= 1);
      type == "object" and (.reviewed_sha | str) and (.state | IN("pass", "fail", "escalated"))
      and (.findings | type == "array") and all(.findings[];
        type == "object" and (.id | str) and (.rule | str) and (.problem | str) and (.scenario | str) and (.fix | str)
        and (.severity | IN("blocker", "major", "minor", "nit")) and (.file == null or (.file | str)) and (.line_start | loc))
    ' "$2" >/dev/null || die "review output invalid: does not match .ai/review-output.schema.json"
    sha="$(jq -r .reviewed_sha "$2")"; [[ "$sha" == "$3" ]] || die "review output is for $sha, head is $3"
    jq -r '.findings[] | "\(.severity) \(.id) \(.file // "-"):\(.line_start // "-") \(.problem)"' "$2"
    # W9: only a blocker with a file:line and a failure scenario fails; any other blocker counts as a major.
    n="$(jq '[.findings[] | select(.severity == "blocker" and (.file // "") != "" and .line_start != null and .scenario != "")] | length' "$2")"
    (( n == 0 )) || die "$n blocker(s) with a location"
    echo "ai-review: no blocker with a location on $3" ;;
  codex)
    [[ $# -eq 3 ]] || exit 2
    json "$2"
    r="$(jq -r --arg bot "$codex_bot" --arg sha "$3" 'if type != "array" then "invalid" else
      [.[] | select(.user.login? == $bot and .commit_id? == $sha)] | sort_by(.id) | last
      | if . == null then "none"
        elif .state == "APPROVED" then "pass"
        elif .state == "COMMENTED" then (if ((.body // "") | test("badge/P[01]-|\\[P[01] Badge\\]")) then "P0/P1 findings" else "pass" end)
        else "state \(.state // "missing")" end end' "$2")"
    case "$r" in
      pass) echo "ai-review: Codex review of $3 has no P0/P1 finding" ;;
      none) die "waiting for Codex review on $3" ;;
      *) die "Codex review of $3 does not pass: $r" ;;
    esac ;;
  evidence)
    [[ $# -eq 3 || $# -eq 4 ]] || exit 2
    json "$2"
    # Trust a check run only through its check suite's workflow run: this workflow file, a PR event, the same head.
    c="$(jq -r --arg sha "$3" --arg cur "${4:-}" '
      if (.check_runs | type) != "array" or (.workflow_runs | type) != "array" then "invalid" else
      (.workflow_runs | map(select(.path == ".github/workflows/ai-review.yml" and .name == "ai-review"
        and (.event | IN("pull_request", "pull_request_review")) and .head_sha == $sha and (.id | tostring) != $cur)
        | {key: (.check_suite_id | tostring), value: true}) | from_entries) as $trusted
      | [.check_runs[] | select(.name == "ai-review" and .app.slug == "github-actions" and .head_sha == $sha
          and $trusted[(.check_suite.id | tostring)] == true)]
      | sort_by(.id) | last
      | if . == null then "none" elif .status != "completed" then .status else .conclusion // "none" end end' "$2")"
    [[ "$c" == success ]] || die "no successful ai-review for $3 (latest: $c)"
    echo "ai-review: latest ai-review for $3 succeeded" ;;
  diff)
    [[ $# -eq 2 ]] || exit 2
    if ! grep -q '[^[:space:]]' "$2" 2>/dev/null; then die "empty diff or failed diff fetch"; fi ;;
  *) echo "usage: $0 family|review|codex|evidence|diff ..." >&2; exit 2 ;;
esac
