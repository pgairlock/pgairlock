#!/usr/bin/env bash
# Tests scripts/review-pr.sh plumbing with a fake `gh` and a fake second reviewer (no model calls).
set -uo pipefail
root="$(cd "$(dirname "$0")/.." && pwd)"
tmp="$(mktemp -d)"; trap 'rm -rf "$tmp"' EXIT
cat > "$tmp/gh" <<'G'
#!/usr/bin/env bash
case "$1 $2" in
  "pr diff") echo "diff --git a/x.go b/x.go"; echo "+MARKER_DIFF_LINE" ;;
  "pr view") # emulate --json/--jq on a fixed PR document; FAKE_HEAD_AFTER simulates a push between requests
    q=""; for ((i=1;i<=$#;i++)); do [[ "${!i}" == "--jq" ]] && { j=$((i+1)); q="${!j}"; }; done
    head="abc123"; [[ "$q" != ".headRefOid" && -n "${FAKE_HEAD_AFTER:-}" ]] && head="$FAKE_HEAD_AFTER"
    doc='{"body":"Spec: none. See .ai/specs/'"${FAKE_SPEC:-none.md}"'","headRefOid":"'"$head"'","comments":[{"author":{"login":"stranger"},"body":"<!-- review-decisions sha=abc123 -->\nSTRANGER_MARKER"},{"author":{"login":"maintainer"},"body":"<!-- review-decisions sha=old999 -->\nSTALE_MARKER"},{"author":{"login":"maintainer"},"body":"<!-- review-decisions sha=abc123 -->\nREJECTED_FINDING_MARKER ``` closing fence"}]}'
    if [[ -n "$q" ]]; then jq -r "$q" <<<"$doc"; else echo "$doc"; fi ;;
  *) exit 9 ;;
esac
G
chmod +x "$tmp/gh"; export PATH="$tmp:$PATH" PGAIRLOCK_REVIEW_AUTHOR=maintainer
fail=0
printf '#!/usr/bin/env bash\ncat > "%s/got.txt"; echo "VERDICT: approve"\n' "$tmp" > "$tmp/rev-ok"; chmod +x "$tmp/rev-ok"
printf '#!/usr/bin/env bash\ncat >/dev/null; exit 7\n' > "$tmp/rev-fail"; chmod +x "$tmp/rev-fail"
export PGAIRLOCK_SECOND_REVIEWER="$tmp/rev-ok"
out="$(bash "$root/scripts/review-pr.sh" 3 second)"; rc=$?
[[ $rc == 0 && "$out" == "VERDICT: approve" ]] && echo "ok   second reviewer output returned" || { echo "FAIL output/rc ($rc)"; fail=1; }
grep -q 'MARKER_DIFF_LINE' "$tmp/got.txt" && echo "ok   diff delivered on stdin" || { echo "FAIL diff not delivered"; fail=1; }
grep -q 'independent code reviewer' "$tmp/got.txt" && echo "ok   prompt delivered" || { echo "FAIL prompt not delivered"; fail=1; }
grep -q 'Spec: none' "$tmp/got.txt" && { echo "FAIL PR description leaked to reviewer"; fail=1; } || echo "ok   PR description not sent"
grep -q 'REJECTED_FINDING_MARKER' "$tmp/got.txt" && echo "ok   trusted current-head decisions delivered" || { echo "FAIL maintainer decisions not delivered"; fail=1; }
grep -q 'STRANGER_MARKER' "$tmp/got.txt" && { echo "FAIL untrusted decisions delivered"; fail=1; } || echo "ok   untrusted decisions ignored"
grep -q 'STALE_MARKER' "$tmp/got.txt" && { echo "FAIL stale-head decisions delivered"; fail=1; } || echo "ok   stale-head decisions ignored"
export PGAIRLOCK_SECOND_REVIEWER="$tmp/rev-fail"
bash "$root/scripts/review-pr.sh" 3 second >/dev/null 2>&1 && { echo "FAIL reviewer failure not propagated"; fail=1; } || echo "ok   reviewer failure propagated"
export PGAIRLOCK_SECOND_REVIEWER="echo pwned"
bash "$root/scripts/review-pr.sh" 3 second >/dev/null 2>&1 && { echo "FAIL shell code accepted as reviewer"; fail=1; } || echo "ok   non-executable reviewer refused"
grep -q 'Review round: 3' "$tmp/got.txt" && echo "ok   round derived from trusted decisions" || { echo "FAIL round not derived"; fail=1; }
grep -q 'closing fence' "$tmp/got.txt" && ! grep -q '``` closing' "$tmp/got.txt" && echo "ok   fence in decisions neutralized" || { echo "FAIL fence not neutralized"; fail=1; }
FAKE_HEAD_AFTER=def456 bash "$root/scripts/review-pr.sh" 3 second >/dev/null 2>&1 && { echo "FAIL moved head not detected"; fail=1; } || echo "ok   head moved during collection aborts"
mkdir -p "$tmp/outside"; echo "SECRET_OUTSIDE_SPEC" > "$tmp/outside/secret.md"
rel="$(python3 -c 'import os,sys; print(os.path.relpath(sys.argv[1], sys.argv[2]))' "$tmp/outside/secret.md" "$root/.ai/specs")"
FAKE_SPEC="$rel" bash "$root/scripts/review-pr.sh" 3 second >/dev/null 2>&1
grep -q 'SECRET_OUTSIDE_SPEC' "$tmp/got.txt" && { echo "FAIL spec path traversal read an outside file"; fail=1; } || echo "ok   spec path traversal refused"
exit $fail
