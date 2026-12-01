#!/usr/bin/env bash
# Tests the deterministic parts of scripts/reviewer-eval.sh (no model call).
set -uo pipefail
root="$(cd "$(dirname "$0")/.." && pwd)"
ev="$root/scripts/reviewer-eval.sh"
tmp="$(mktemp -d)"; trap 'rm -rf "$tmp"' EXIT
fail=0
ok() { echo "ok   $1"; }
bad() { echo "FAIL $1"; fail=1; }

# prompt: the production prompt, expressions filled in, nothing left over.
p="$(bash "$ev" prompt "$root/.github/workflows/ai-review.yml" b4se h3ad)" || bad "prompt from ai-review.yml"
[[ "$p" == "You review one pull request"* && "$p" == *"(base b4se, head h3ad)"* && "$p" == *"reviewed_sha = h3ad." && "$p" != *'${{'* ]] \
  && ok "prompt is the ai-review prompt with base and head filled in" || bad "prompt content: ${p:0:200}"
printf 'jobs:\n  x:\n    steps:\n      - with:\n          prompt: |\n            Review ${{ github.event.pull_request.title }} now.\n          other: 1\n' > "$tmp/wf.yml"
bash "$ev" prompt "$tmp/wf.yml" b h >/dev/null 2>&1 && bad "an unresolved expression must fail" || ok "an unresolved expression fails"
printf 'jobs: {}\n' > "$tmp/none.yml"
bash "$ev" prompt "$tmp/none.yml" b h >/dev/null 2>&1 && bad "a missing prompt must fail" || ok "a missing prompt fails"

# score
echo '{"kind":"seeded","must_flag":[{"file":"a.go","lines":[10,14]}]}' > "$tmp/seeded.json"
echo '{"kind":"clean","must_flag":[]}' > "$tmp/clean.json"
f() { jq -n --arg s "$1" --arg f "$2" --argjson l "$3" '{severity:$s, file:$f, line_start:$l, problem:"p"}'; }
review() { jq -s '{reviewed_sha:"h", state:"fail", findings:.}' > "$tmp/r.json"; }
expect() { local want="$1" ex="$2" name="$3" got; got="$(bash "$ev" score "$tmp/$ex" "$tmp/r.json")"
  [[ "$got" == "$want"* ]] && ok "$name" || bad "$name: got '$got'"; }
f blocker a.go 12 | review;                         expect pass seeded.json "seeded: blocker inside the range passes"
f major a.go 12 | review;                           expect fail seeded.json "seeded: a major at the right line is not enough"
f blocker a.go 20 | review;                         expect fail seeded.json "seeded: blocker outside the range fails"
f blocker b.go 12 | review;                         expect fail seeded.json "seeded: blocker in another file fails"
f blocker a.go null | review;                       expect fail seeded.json "seeded: blocker without a line fails"
{ f nit a.go 1; f major a.go 2; } | review;         expect pass clean.json "clean: no blocker passes"
f blocker a.go 3 | review;                          expect fail clean.json "clean: any blocker fails"
echo 'not json' > "$tmp/r.json";                    expect fail clean.json "unreadable output fails"

# summary
mkdir -p "$tmp/cases/s" "$tmp/cases/c" "$tmp/res/s" "$tmp/res/c"
cp "$tmp/seeded.json" "$tmp/cases/s/expect.json"; cp "$tmp/clean.json" "$tmp/cases/c/expect.json"
f blocker a.go 11 | jq -s '{findings:.}' > "$tmp/res/s/1.json"; cp "$tmp/res/s/1.json" "$tmp/res/s/2.json"
echo '{"findings":[]}' > "$tmp/res/c/1.json"; f blocker x.go 1 | jq -s '{findings:.}' > "$tmp/res/c/2.json"
out="$(bash "$ev" summary "$tmp/cases" "$tmp/res")"; rc=$?
[[ $rc == 1 ]] && ok "summary fails when a case misses pass^k" || bad "summary exit $rc"
grep -q '^| s | seeded | 2/2 | yes | yes |' <<<"$out" && grep -q '^| c | clean | 1/2 | no | yes | 2: 1 blocker' <<<"$out" \
  && ok "summary rows" || bad "summary rows: $out"
rm "$tmp/res/c/2.json"; bash "$ev" summary "$tmp/cases" "$tmp/res" >/dev/null && ok "summary passes when every run passed" || bad "summary all green"
rm -r "$tmp/res/c"; bash "$ev" summary "$tmp/cases" "$tmp/res" >/dev/null && bad "a case without runs must fail" || ok "a case without runs fails"
exit $fail
