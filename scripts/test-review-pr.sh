#!/usr/bin/env bash
# Tests scripts/review-pr.sh plumbing with a fake `gh` and a fake second reviewer (no model calls).
set -uo pipefail
root="$(cd "$(dirname "$0")/.." && pwd)"
tmp="$(mktemp -d)"; trap 'rm -rf "$tmp"' EXIT
cat > "$tmp/gh" <<'G'
#!/usr/bin/env bash
case "$1 $2" in
  "pr diff") echo "diff --git a/x.go b/x.go"; echo "+MARKER_DIFF_LINE" ;;
  "pr view") echo "Spec: none" ;;
  *) exit 9 ;;
esac
G
chmod +x "$tmp/gh"; export PATH="$tmp:$PATH"
fail=0
export PGAIRLOCK_SECOND_REVIEWER="cat > $tmp/got.txt; echo 'VERDICT: approve'"
out="$(bash "$root/scripts/review-pr.sh" 3 second)"; rc=$?
[[ $rc == 0 && "$out" == "VERDICT: approve" ]] && echo "ok   second reviewer output returned" || { echo "FAIL output/rc ($rc)"; fail=1; }
grep -q 'MARKER_DIFF_LINE' "$tmp/got.txt" && echo "ok   diff delivered on stdin" || { echo "FAIL diff not delivered"; fail=1; }
grep -q 'independent code reviewer' "$tmp/got.txt" && echo "ok   prompt delivered" || { echo "FAIL prompt not delivered"; fail=1; }
grep -q 'Spec: none' "$tmp/got.txt" && { echo "FAIL PR description leaked to reviewer"; fail=1; } || echo "ok   PR description not sent"
export PGAIRLOCK_SECOND_REVIEWER="cat >/dev/null; exit 7"
bash "$root/scripts/review-pr.sh" 3 second >/dev/null 2>&1 && { echo "FAIL reviewer failure not propagated"; fail=1; } || echo "ok   reviewer failure propagated"
exit $fail
