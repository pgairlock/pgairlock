#!/usr/bin/env bash
# Reviewer prompt evals: deterministic parts. The model runs in .github/workflows/reviewer-evals.yml.
#
#   prompt <ai-review.yml> <base sha> <head sha>
#       Print the reviewer prompt exactly as ai-review uses it (the `prompt: |` block of the review step), with the
#       base and head expressions filled in. Fails if any other ${{ }} expression is left, so the eval never runs a
#       prompt that differs from production.
#   score <expect.json> <review.json>
#       One run: print "pass" or "fail: <why>". seeded: some blocker in each must_flag file with line_start inside
#       its lines range. clean: no blocker. An unreadable review is a failure.
#   summary <cases dir> <results dir>
#       Markdown table per case (results/<case>/*.json, one file per run): runs passed, pass^k (all k passed) and
#       pass@k (at least one passed). Exits 1 unless every case passed every run.
set -euo pipefail

prompt() {
  local wf="$1" base="$2" head="$3" out
  out="$(awk '
    /^ *prompt: \|$/ { indent = match($0, /[^ ]/); getline; body = 1 }
    body {
      if ($0 != "" && match($0, /[^ ]/) <= indent) exit
      print substr($0, indent + 2)
    }' "$wf")"
  [[ -n "$out" ]] || { echo "reviewer-eval: no prompt block in $wf" >&2; return 1; }
  out="${out//'${{ github.event.pull_request.base.sha }}'/$base}"
  out="${out//'${{ github.event.pull_request.head.sha }}'/$head}"
  if grep -q '\${{' <<<"$out"; then echo "reviewer-eval: unresolved expression in the prompt: $(grep -o '\${{[^}]*}}' <<<"$out" | head -1)" >&2; return 1; fi
  printf '%s\n' "$out"
}

score() {
  local expect="$1" review="$2"
  jq -e '.findings | type == "array"' "$review" >/dev/null 2>&1 || { echo "fail: no findings array in the review output"; return 0; }
  jq -r --slurpfile e "$expect" '
    $e[0] as $e
    | [.findings[] | select(.severity == "blocker")] as $b
    | if $e.kind == "clean" then
        (if ($b | length) == 0 then "pass" else "fail: \($b | length) blocker(s) on a clean change: " + ($b | map("\(.file):\(.line_start) \(.problem[0:80])") | join("; ")) end)
      else
        ([$e.must_flag[] as $m | select([$b[] | select(.file == $m.file and (.line_start // 0) >= $m.lines[0] and (.line_start // 0) <= $m.lines[1])] | length == 0) | "\($m.file):\($m.lines[0])-\($m.lines[1])"]) as $missed
        | if ($missed | length) == 0 then "pass" else "fail: no blocker at " + ($missed | join(", ")) + " (blockers: " + (if ($b | length) == 0 then "none" else ($b | map("\(.file):\(.line_start)") | join(", ")) end) + ")" end
      end' "$review"
}

summary() {
  local cases="$1" results="$2" all_ok=0 c k p r
  echo "| Case | Kind | Runs passed | pass^k | pass@k | Failures |"
  echo "|---|---|---|---|---|---|"
  for dir in "$cases"/*/; do
    c="$(basename "$dir")"; k=0; p=0; r=""
    for f in "$results/$c"/*.json; do
      [[ -e "$f" ]] || continue
      k=$((k + 1)); s="$(score "$dir/expect.json" "$f")"
      if [[ "$s" == pass ]]; then p=$((p + 1)); else r+="${r:+<br>}$(basename "$f" .json): ${s#fail: }"; fi
    done
    (( k > 0 && p == k )) || all_ok=1
    echo "| $c | $(jq -r .kind "$dir/expect.json") | $p/$k | $( ((k > 0 && p == k)) && echo yes || echo no) | $( ((p > 0)) && echo yes || echo no) | ${r//|/\\|} |"
  done
  return $all_ok
}

cmd="${1:-}"; shift || true
case "$cmd" in
  prompt) prompt "$@" ;;
  score) score "$@" ;;
  summary) summary "$@" ;;
  *) echo "usage: $0 prompt|score|summary ..." >&2; exit 2 ;;
esac
