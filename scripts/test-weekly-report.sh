#!/usr/bin/env bash
# Tests scripts/weekly-report.sh with a fake `gh` on PATH and a fixed clock.
set -uo pipefail
root="$(cd "$(dirname "$0")/.." && pwd)"
tmp="$(mktemp -d)"; trap 'rm -rf "$tmp"' EXIT
mkdir -p "$tmp/repo/scripts" "$tmp/repo/.ai"
cp "$root/scripts/weekly-report.sh" "$root/scripts/pr-queue.sh" "$root/scripts/check-ruleset.sh" "$tmp/repo/scripts/"
mkdir -p "$tmp/repo/.github/rulesets"
echo '{"name":"main rules","target":"branch","enforcement":"active","conditions":{},"rules":[{"type":"deletion"}]}' > "$tmp/repo/.github/rulesets/main.json"
printf '# Lessons\n## L1: x\n- **Rule:** y\n## Inbox\nCandidates.\n- 2025-11-20: one\n- 2025-11-21: two\n' > "$tmp/repo/.ai/lessons.md"
cat > "$tmp/gh" <<'EOF2'
#!/usr/bin/env bash
case "$1 $2" in
  "api graphql") jq -n '{data:{repository:{pullRequests:{nodes:[
      {number:5, title:"old one", isDraft:false, createdAt:"2025-11-20T16:00:00Z", mergeable:"MERGEABLE", isInMergeQueue:false,
       headRefOid:"abc", author:{login:"bot"}, labels:{nodes:[]}, reviewThreads:{nodes:[]},
       commits:{nodes:[{commit:{oid:"abc", statusCheckRollup:{contexts:{nodes:[{__typename:"CheckRun", name:"b", status:"COMPLETED", conclusion:"SUCCESS", startedAt:"x"}]}}}}]}}]}}}}' ;;
  "pr list") [[ " $* " == *" --search merged:>=2025-11-17 "* ]] || { echo "bad search: $*" >&2; exit 9; }
    echo '[{"number":1,"title":"a","createdAt":"2025-11-23T00:00:00Z","mergedAt":"2025-11-23T01:00:00Z"},
           {"number":2,"title":"b","createdAt":"2025-11-23T00:00:00Z","mergedAt":"2025-11-23T03:00:00Z"},
           {"number":3,"title":"c","createdAt":"2025-11-23T00:00:00Z","mergedAt":"2025-11-23T10:00:00Z"},
           {"number":4,"title":"too old","createdAt":"2025-11-01T00:00:00Z","mergedAt":"2025-11-17T00:00:00Z"}]' ;;
  "run list") if [[ " $* " == *" --workflow first-proof.yml "* ]]; then
      [[ -n "${FAKE_NO_FIRST_PROOF:-}" ]] && { echo '[]'; exit 0; }
      echo '[{"databaseId":42,"conclusion":"success","createdAt":"2025-11-24T05:40:00Z","url":"u42"}]'; exit 0; fi
    echo '[{"workflowName":"ci","event":"push","conclusion":"failure","url":"u1","createdAt":"2025-11-22T00:00:00Z"},
           {"workflowName":"ci","event":"push","conclusion":"success","url":"u2","createdAt":"2025-11-22T00:00:00Z"},
           {"workflowName":"guards","event":"push","conclusion":"cancelled","url":"u3","createdAt":"2025-11-22T00:00:00Z"}]' ;;
  "run download") [[ " $* " == *" 42 "*" -n first-proof "* ]] || { echo "bad download: $*" >&2; exit 9; }
    a="$*"; d="${a##* -D }"; d="${d%% *}"; mkdir -p "$d"
    echo '{"version":"v0.2.0","ok":true,"total_ms":125400,"first_proof_ms":98000,"limit_ms":300000,
      "steps":[{"name":"install (release v0.2.0)","ms":2345,"status":"ok"},{"name":"2. Demo template","ms":61000,"status":"ok"}]}' > "$d/first-proof.json" ;;
  "api repos/o/r/rulesets") echo '[{"id":7,"name":"main rules"}]' ;;
  "api repos/o/r/rulesets/7") echo "{\"name\":\"main rules\",\"target\":\"branch\",\"enforcement\":\"${FAKE_ENFORCEMENT:-active}\",\"conditions\":{},\"rules\":[{\"type\":\"deletion\"}],\"bypass_actors\":[]}" ;;
  "issue list") echo '[{"number":9,"title":"newer","createdAt":"2025-11-10T00:00:00Z"},{"number":8,"title":"older","createdAt":"2025-10-01T00:00:00Z"}]' ;;
  *) echo "unexpected gh call: $*" >&2; exit 9 ;;
esac
EOF2
chmod +x "$tmp/gh"
export PATH="$tmp:$PATH" PGAIRLOCK_NOW=1764000000 # 2025-11-24T16:00:00Z
out="$(bash "$tmp/repo/scripts/weekly-report.sh" 7 o/r)" || { echo "FAIL weekly-report.sh exited $?"; exit 1; }
fail=0
has() { if grep -qF -- "$1" <<<"$out"; then echo "ok   $2"; else echo "FAIL $2: missing '$1'"; echo "$out"; fail=1; fi; }
has "since 2025-11-17T16:00:00Z" "window start"
has "| #5 old one | 96h | maintainer | all checks green on the head: enqueue |" "queue row from pr-queue.sh"
has "Open longer than 48h: #5." "stale PR flagged"
has "3 PR(s) merged; time open: median 3h, longest 10h." "merged PRs outside the window are dropped"
has "1 failed run(s) of 3:" "cancelled runs are not failures"
has "- ci (1): u1" "failures grouped by workflow"
has "2 open; oldest: #8 older; #9 newer." "follow-ups oldest first"
has "2 candidate(s)." "lesson inbox counted"
has "- 2025-11-21: two" "inbox lines listed"
has "- ruleset 'main rules' matches .github/rulesets/main.json" "ruleset in sync"
has "Latest run 2025-11-24T05:40:00Z: success (u42)" "first-proof run linked"
has "v0.2.0: total 125.4 s (limit 300 s), first proof after 98.0 s; install (release v0.2.0) 2.3 s, 2. Demo template 61.0 s." "first-proof timings"
out="$(FAKE_NO_FIRST_PROOF=1 bash "$tmp/repo/scripts/weekly-report.sh" 7 o/r)" || { echo "FAIL weekly-report.sh exited $? without a first-proof run"; exit 1; }
has "No first-proof run yet." "missing first-proof run is not fatal"
out="$(FAKE_ENFORCEMENT=evaluate bash "$tmp/repo/scripts/weekly-report.sh" 7 o/r)" || { echo "FAIL weekly-report.sh exited $? on drift"; exit 1; }
has "**drift** (rc 1)" "ruleset drift is reported, not fatal"
has '+  "enforcement": "evaluate",' "drift shows the live value"
exit $fail
