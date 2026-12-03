#!/usr/bin/env bash
# Weekly maintenance report in Markdown on stdout. Read-only: the workflow that calls it posts the result.
#
# Sections: whose move on open PRs (scripts/pr-queue.sh), PRs merged in the window with their time open,
# failed workflow runs on main (flaky or broken main), ruleset drift against .github/rulesets/, open follow-up issues,
# lesson inbox candidates and the step timings of the latest first-proof run (scripts/first-proof.sh, its artifact).
# Usage: scripts/weekly-report.sh [days=7] [owner/repo]
set -euo pipefail
root="$(cd "$(dirname "$0")/.." && pwd)"
days="${1:-7}"
repo="${2:-$(gh repo view --json nameWithOwner --jq .nameWithOwner)}"
now="${PGAIRLOCK_NOW:-$(date -u +%s)}"
since="$(jq -nr --argjson t "$((now - days * 86400))" '$t | todate')"
since_day="${since%%T*}"

queue="$(PGAIRLOCK_NOW="$now" bash "$root/scripts/pr-queue.sh" --json "$repo")"
merged="$(gh pr list -R "$repo" --state merged --search "merged:>=$since_day" --limit 200 --json number,title,createdAt,mergedAt)"
runs="$(gh run list -R "$repo" --branch main --created ">=$since_day" --limit 500 --json workflowName,event,conclusion,url,createdAt)"
followups="$(gh issue list -R "$repo" --label follow-up --state open --limit 200 --json number,title,createdAt)"
fp_run="$(gh run list -R "$repo" --workflow first-proof.yml --limit 1 --json databaseId,conclusion,createdAt,url 2>/dev/null || echo '[]')"
fp='null'
fp_id="$(jq -r '.[0].databaseId // empty' <<<"$fp_run")"
if [[ -n "$fp_id" ]]; then
  fp_dir="$(mktemp -d)"
  gh run download "$fp_id" -R "$repo" -n first-proof -D "$fp_dir" >/dev/null 2>&1 && fp="$(jq -c . "$fp_dir/first-proof.json" 2>/dev/null || echo null)"
  rm -rf "$fp_dir"
fi
inbox="$(awk '/^## Inbox/{f=1; next} /^## /{f=0} f && /^- /' "$root/.ai/lessons.md")"
ruleset=""
for f in "$root"/.github/rulesets/*.json; do
  [[ -e "$f" ]] || continue
  r="$(cd "$root" && bash scripts/check-ruleset.sh check "${f#"$root"/}" "$repo" 2>&1)" && ruleset+="- ${r}"$'\n' \
    || ruleset+="- **drift** (rc $?): fix GitHub or refresh the file with scripts/check-ruleset.sh export"$'\n\n```diff\n'"$r"$'\n```\n'
done

jq -nr --argjson q "$queue" --argjson m "$merged" --argjson r "$runs" --argjson f "$followups" \
  --argjson fprun "$fp_run" --argjson fp "$fp" \
  --arg inbox "$inbox" --arg ruleset "$ruleset" --arg since "$since" --argjson days "$days" --argjson now "$now" '
  def hours($a; $b): (($b | fromdateiso8601) - ($a | fromdateiso8601)) / 3600;
  def median: sort | if length == 0 then null elif length % 2 == 1 then .[length / 2 | floor] else (.[length / 2 - 1] + .[length / 2]) / 2 end;
  def secs: (. / 100 | round / 10 | tostring | if test("\\.") then . else . + ".0" end) + " s";
  def fmt: if . == null then "n/a" else (. * 10 | round / 10 | tostring) + "h" end;
  ($m | map(select(.mergedAt >= $since))) as $m
  | ($r | map(select(.createdAt >= $since))) as $r
  | ($m | map(hours(.createdAt; .mergedAt))) as $open_h
  | ($r | map(select(.conclusion | IN("failure", "timed_out", "startup_failure")))) as $red
  | ($inbox | split("\n") | map(select(length > 0))) as $lessons
  | [
    "## Weekly maintenance: last \($days) days (since \($since))",
    "",
    "### Open pull requests: whose move",
    (if ($q | length) == 0 then "None open." else
      "| PR | Age | Next | Why |", "|---|---|---|---|",
      ($q[] | "| #\(.number) \(.title | gsub("\\|"; "\\|")) | \(.age_h)h | \(.next) | \(.why) |") end),
    (if ($q | map(select(.age_h >= 48)) | length) > 0
      then "", "Open longer than 48h: \($q | map(select(.age_h >= 48)) | map("#\(.number)") | join(", "))." else empty end),
    "",
    "### Merged",
    "\($m | length) PR(s) merged; time open: median \($open_h | median | fmt), longest \($open_h | max | fmt).",
    "",
    "### Failed runs on main",
    (if ($red | length) == 0 then "None." else
      "\($red | length) failed run(s) of \($r | length):",
      ($red | group_by(.workflowName) | map("- \(.[0].workflowName) (\(length)): \(map(.url) | .[0:3] | join(" "))") | .[]) end),
    "",
    "### Ruleset",
    (if $ruleset == "" then "No ruleset files under .github/rulesets." else ($ruleset | rtrimstr("\n")) end),
    "",
    "### Follow-up issues",
    (if ($f | length) == 0 then "None open." else
      "\($f | length) open; oldest: " + ($f | sort_by(.createdAt) | .[0:5] | map("#\(.number) \(.title)") | join("; ")) + "." end),
    "",
    "### Lesson inbox",
    (if ($lessons | length) == 0 then "Empty." else
      "\($lessons | length) candidate(s). Promote one to an entry when it has happened twice; drop the ones that will not recur.",
      ($lessons[] ) end),
    "",
    "### First proof (clean machine)",
    (if ($fprun | length) == 0 then "No first-proof run yet." else
      "Latest run \($fprun[0].createdAt): \($fprun[0].conclusion) (\($fprun[0].url))",
      (if $fp == null then "Timings unavailable (no artifact)." else
        "\($fp.version): total \($fp.total_ms | secs) (limit \($fp.limit_ms | secs | sub("\\.0 s$"; " s"))), first proof after \($fp.first_proof_ms | secs); "
        + ($fp.steps | map("\(.name) \(.ms | secs)") | join(", ")) + "." end) end)
  ] | .[]'
