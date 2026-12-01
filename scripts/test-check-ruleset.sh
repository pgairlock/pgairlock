#!/usr/bin/env bash
# Tests scripts/check-ruleset.sh with a fake `gh` serving one live ruleset.
set -uo pipefail
root="$(cd "$(dirname "$0")/.." && pwd)"
tmp="$(mktemp -d)"; trap 'rm -rf "$tmp"' EXIT
cat > "$tmp/gh" <<'EOF2'
#!/usr/bin/env bash
case "$1 $2" in
  "api repos/o/r/rulesets") echo '[{"id":7,"name":"main rules"},{"id":8,"name":"other"}]' ;;
  "api repos/o/r/rulesets/7") cat "$FAKE_LIVE" ;;
  *) echo "unexpected gh call: $*" >&2; exit 9 ;;
esac
EOF2
chmod +x "$tmp/gh"
export PATH="$tmp:$PATH" FAKE_LIVE="$tmp/live.json"
live() { # <required checks json array> [extra jq]
  jq -n --argjson c "$1" '{id:7, name:"main rules", target:"branch", enforcement:"active", source:"o/r",
    conditions:{ref_name:{include:["~DEFAULT_BRANCH"], exclude:[]}},
    bypass_actors:[{actor_id:1, actor_type:"RepositoryRole"}], current_user_can_bypass:"always",
    rules:[{type:"deletion"}, {type:"required_status_checks", parameters:{strict_required_status_checks_policy:false,
      required_status_checks:($c | map({context:.}))}}]}' | jq "${2:-.}" > "$FAKE_LIVE"; }
fail=0
expect() { local want="$1" name="$2" out rc; out="$(bash "$root/scripts/check-ruleset.sh" "${@:3}" 2>&1)"; rc=$?
  [[ "$rc" == "$want" ]] && echo "ok   $name" || { echo "FAIL $name: exit $rc: $out"; fail=1; }; }

live '["b","a"]'
bash "$root/scripts/check-ruleset.sh" export "main rules" o/r > "$tmp/file.json" || { echo "FAIL export"; fail=1; }
jq -e 'has("bypass_actors") | not' "$tmp/file.json" >/dev/null && echo "ok   export leaves out bypass_actors" || { echo "FAIL bypass_actors exported"; fail=1; }
jq -e '[.rules[] | select(.type == "required_status_checks") | .parameters.required_status_checks[].context] == ["a","b"]' "$tmp/file.json" >/dev/null \
  && echo "ok   export sorts required checks" || { echo "FAIL required checks not sorted"; fail=1; }
expect 0 "the exported file matches" check "$tmp/file.json" o/r
live '["a","b"]';                              expect 0 "check order does not matter" check "$tmp/file.json" o/r
live '["a","b"]' '.bypass_actors = []';        expect 0 "bypass_actors visibility does not matter" check "$tmp/file.json" o/r
live '["a"]';                                  expect 1 "a removed required check is drift" check "$tmp/file.json" o/r
grep -q '"context": "b"' <<<"$(bash "$root/scripts/check-ruleset.sh" check "$tmp/file.json" o/r)" && echo "ok   drift prints the diff" || { echo "FAIL drift diff"; fail=1; }
live '["a","b"]' '.enforcement = "evaluate"';  expect 1 "enforcement change is drift" check "$tmp/file.json" o/r
jq '.name = "missing"' "$tmp/file.json" > "$tmp/missing.json"; expect 2 "an unknown ruleset name fails" check "$tmp/missing.json" o/r
exit $fail
