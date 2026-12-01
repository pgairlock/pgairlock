#!/usr/bin/env bash
# Tests scripts/pr-queue.sh with a fake `gh` on PATH: one PR per branch of the "next owner" decision.
set -uo pipefail
root="$(cd "$(dirname "$0")/.." && pwd)"
tmp="$(mktemp -d)"; trap 'rm -rf "$tmp"' EXIT
cat > "$tmp/gh" <<'EOF'
#!/usr/bin/env bash
case "$1 $2" in
  "api graphql") cat "$FAKE_GQL" ;;
  *) echo "unexpected gh call: $*" >&2; exit 9 ;;
esac
EOF
chmod +x "$tmp/gh"
export PATH="$tmp:$PATH" FAKE_GQL="$tmp/gql.json" PGAIRLOCK_NOW=1764000000 # 2025-11-24T16:00:00Z

ok='{"__typename":"CheckRun","name":"build + unit","status":"COMPLETED","conclusion":"SUCCESS","startedAt":"2025-11-24T10:00:00Z"}'
# pr <number> <head> <commit oid> <labels json> <checks json> [mergeable] [draft] [in queue] [unresolved threads]
pr() {
  jq -n --argjson n "$1" --arg h "$2" --arg c "$3" --argjson l "$4" --argjson k "$5" --arg m "${6:-MERGEABLE}" \
    --argjson d "${7:-false}" --argjson q "${8:-false}" --argjson u "${9:-0}" \
    '{number:$n, title:"t", isDraft:$d, createdAt:"2025-11-24T12:00:00Z", mergeable:$m, isInMergeQueue:$q, headRefOid:$h,
      author:{login:"bot"}, labels:{nodes:($l|map({name:.}))},
      reviewThreads:{nodes:([range($u)]|map({isResolved:false}) + [{isResolved:true}])},
      commits:{nodes:[{commit:{oid:$c, statusCheckRollup:{contexts:{nodes:$k}}}}]}}'
}
red_ai='{"__typename":"CheckRun","name":"ai-review","status":"COMPLETED","conclusion":"FAILURE","startedAt":"2025-11-24T10:00:00Z"}'
old_red='{"__typename":"CheckRun","name":"build + unit","status":"COMPLETED","conclusion":"FAILURE","startedAt":"2025-11-24T09:00:00Z"}'
running='{"__typename":"CheckRun","name":"integration (postgres 17)","status":"IN_PROGRESS","conclusion":null,"startedAt":"2025-11-24T11:00:00Z"}'
stale_status='{"__typename":"CheckRun","name":"private-check","status":"IN_PROGRESS","conclusion":"SUCCESS","startedAt":"2025-11-24T10:00:00Z"}'
status_red='{"__typename":"StatusContext","context":"ext","state":"ERROR","createdAt":"2025-11-24T10:00:00Z"}'
{
  pr 1 aaaaaaa1 aaaaaaa1 '[]' "[$ok]"
  pr 2 aaaaaaa2 aaaaaaa2 '["status:blocked"]' "[$ok]"
  pr 3 aaaaaaa3 aaaaaaa3 '[]' "[$ok]" MERGEABLE true
  pr 4 aaaaaaa4 aaaaaaa4 '[]' "[$ok]" MERGEABLE false true
  pr 5 aaaaaaa5 aaaaaaa5 '[]' "[$ok]" CONFLICTING
  pr 6 aaaaaaa6 aaaaaaa6 '[]' "[$ok,$running]"
  pr 7 aaaaaaa7 aaaaaaa7 '[]' "[$ok,$red_ai]" MERGEABLE false false 2
  pr 8 aaaaaaa8 aaaaaaa8 '[]' "[$ok]" MERGEABLE false false 1
  pr 9 aaaaaaa9 bbbbbbb9 '[]' "[$ok]"
  pr 10 aaaaa10 aaaaa10 '[]' "[$old_red,$ok]"
  pr 11 aaaaa11 aaaaa11 '[]' "[$ok,$status_red]"
  pr 12 aaaaa12 aaaaa12 '[]' "[$ok]" UNKNOWN
  pr 13 aaaaa13 aaaaa13 '[]' "[$ok,$stale_status]"
} | jq -s '{data:{repository:{pullRequests:{nodes:.}}}}' > "$FAKE_GQL"

out="$(bash "$root/scripts/pr-queue.sh" o/r)" || { echo "FAIL pr-queue.sh exited $?"; exit 1; }
fail=0
expect() { # <number> <next> <reason substring> <name>
  local line; line="$(awk -F'\t' -v n="#$1" '$1 == n' <<<"$out")"
  if [[ "$(cut -f4 <<<"$line")" == "$2" && "$(cut -f5 <<<"$line")" == *"$3"* ]]; then echo "ok   $4"
  else echo "FAIL $4: got '$line'"; fail=1; fi
}
expect 1 maintainer "all checks green" "green head: maintainer enqueues"
expect 2 maintainer "status:blocked" "status:blocked wins over green checks"
expect 3 author "draft" "draft belongs to the author"
expect 4 queue "merge queue" "a queued PR waits for the queue"
expect 5 author "rebase" "conflicts go back to the author"
expect 6 ci "integration (postgres 17)" "a running check waits for CI"
expect 7 author "2 unresolved" "red ai-review goes to the author with the thread count"
expect 8 author "1 unresolved" "unresolved thread blocks a green PR"
expect 9 ci "no checks on the head" "checks of an older commit do not count"
expect 10 maintainer "all checks green" "an older failed run is superseded by a newer success"
expect 11 author "red: ext" "a failed commit status counts as red"
expect 12 ci "mergeability" "unknown mergeability is not ready"
expect 13 maintainer "all checks green" "a check with a conclusion is done even if still reported IN_PROGRESS"
[[ "$(awk -F'\t' '$1 == "#1" {print $2 "\t" $3}' <<<"$out")" == $'aaaaaaa\t4h' ]] && echo "ok   head and age columns" || { echo "FAIL head/age: $out"; fail=1; }
jq -e 'length == 13 and .[0].next == "maintainer" and .[6].unresolved == 2' <<<"$(bash "$root/scripts/pr-queue.sh" --json o/r)" >/dev/null \
  && echo "ok   --json output" || { echo "FAIL --json output"; fail=1; }
exit $fail
