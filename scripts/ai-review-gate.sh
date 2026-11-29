#!/usr/bin/env bash
# AI review gate (spec .ai/specs/2026-11-29-delivery-workflow.md, W7/W9). The verdict is computed here, never by the model.
#   family   <login>                 print claude|codex|unknown for a PR author login
#   review   <output.json> <head>    reviewer JSON: fail if invalid, not for <head>, or a blocker has file+line
#   codex    <reviews.json> <head>   PR reviews array: pass only if the Codex Connector reviewed <head>
#   evidence <check-runs.json>       pass only if the latest completed ai-review run (github-actions) succeeded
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
    jq -e --arg bot "$codex_bot" --arg sha "$3" 'type == "array" and any(.[]; .user.login == $bot and .commit_id == $sha)' "$2" >/dev/null \
      || die "waiting for Codex review on $3"
    echo "ai-review: Codex reviewed $3" ;;
  evidence)
    [[ $# -eq 2 ]] || exit 2
    json "$2"
    c="$(jq -r '[.check_runs[]? | select(.name == "ai-review" and .app.slug == "github-actions" and .status == "completed")]
      | sort_by(.completed_at) | last | .conclusion // "none"' "$2")"
    [[ "$c" == success ]] || die "no successful ai-review for this head (latest: $c)"
    echo "ai-review: latest ai-review succeeded" ;;
  diff)
    [[ $# -eq 2 ]] || exit 2
    if ! grep -q '[^[:space:]]' "$2" 2>/dev/null; then die "empty diff or failed diff fetch"; fi ;;
  *) echo "usage: $0 family|review|codex|evidence|diff ..." >&2; exit 2 ;;
esac
