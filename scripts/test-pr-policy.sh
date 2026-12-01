#!/usr/bin/env bash
# Tests scripts/pr-policy.sh (W2 stacks, W3 size, W4 WIP by class) with a fake `gh` on PATH.
# The fake serves one JSON fixture per endpoint: the `repos/...` argument with / ? & = replaced by _.
set -uo pipefail
root="$(cd "$(dirname "$0")/.." && pwd)"
tmp="$(mktemp -d)"; trap 'rm -rf "$tmp"' EXIT
cat > "$tmp/gh" <<'EOF'
#!/usr/bin/env bash
[[ "$1" == "api" ]] || { echo "unexpected gh call: $*" >&2; exit 9; }
for a in "$@"; do [[ "$a" == repos/* ]] && f="$FAKE_FIX/$(tr '/?&=' '____' <<<"$a").json"; done
[[ -f "${f:-}" ]] || { echo "gh: Not Found (HTTP 404)" >&2; exit 1; }
cat "$f"
EOF
chmod +x "$tmp/gh"
export PATH="$tmp:$PATH"
fail=0 n=0

scenario() { n=$((n + 1)); export FAKE_FIX="$tmp/s$n"; mkdir -p "$FAKE_FIX"; : > "$FAKE_FIX/open.jsonl"; }
# pr <number> <base> <head> <draft> [label...]: an open PR with no files and no label events
pr() {
  local num="$1" base="$2" head="$3" draft="$4"; shift 4
  jq -cn --argjson n "$num" --arg b "$base" --arg h "$head" --argjson d "$draft" \
    '{number:$n, state:"open", draft:$d, base:{ref:$b}, head:{ref:$h}, labels:($ARGS.positional|map({name:.}))}' --args "$@" \
    | tee "$FAKE_FIX/repos_o_r_pulls_$num.json" >> "$FAKE_FIX/open.jsonl"
  echo '[]' > "$FAKE_FIX/repos_o_r_pulls_${num}_files_per_page_100.json"
  echo '[]' > "$FAKE_FIX/repos_o_r_issues_${num}_events_per_page_100.json"
}
close() { jq -c --argjson n "$1" 'select(.number != $n)' "$FAKE_FIX/open.jsonl" > "$FAKE_FIX/o" && mv "$FAKE_FIX/o" "$FAKE_FIX/open.jsonl"; }
# files <number> <path>:<added lines>...
files() {
  local num="$1"; shift
  printf '%s\n' "$@" | jq -R 'split(":") | {filename: .[0], additions: (.[1] | tonumber), deletions: 0}' | jq -s . \
    > "$FAKE_FIX/repos_o_r_pulls_${num}_files_per_page_100.json"
}
# event <number> <labeled|unlabeled> <label> <actor>
event() {
  local f="$FAKE_FIX/repos_o_r_issues_$1_events_per_page_100.json"
  jq --arg e "$2" --arg l "$3" --arg a "$4" '. + [{event:$e, label:{name:$l}, actor:{login:$a}}]' "$f" > "$f.n" && mv "$f.n" "$f"
}
perm() { jq -n --arg r "$2" '{role_name:$r}' > "$FAKE_FIX/repos_o_r_collaborators_$1_permission.json"; }
# expect <pr> <exit code> <output substring> <name>
expect() {
  jq -s . "$FAKE_FIX/open.jsonl" > "$FAKE_FIX/repos_o_r_pulls_state_open_per_page_100.json"
  local out code; out="$(bash "$root/scripts/pr-policy.sh" "$1" o/r 2>&1)"; code=$?
  if [[ "$code" == "$2" && "$out" == *"$3"* ]]; then echo "ok   $4"
  else echo "FAIL $4: exit $code, output: $out"; fail=1; fi
}

# --- W3 size
scenario; pr 1 main f1 false; files 1 pkg/a/a.go:601
expect 1 1 "601 changed lines" "W3: 601 changed lines fail"
scenario; pr 1 main f1 false; files 1 pkg/a/a.go:400 pkg/a/b.go:200
expect 1 0 "pr-policy: ok (feature)" "W3: 600 changed lines pass"
scenario; pr 1 main f1 false size:exception; files 1 pkg/a/a.go:601; event 1 labeled size:exception boss; perm boss maintain
expect 1 0 "pr-policy: ok (feature)" "W3: same diff with size:exception by a maintainer passes"
scenario; pr 1 main f1 false size:exception; files 1 pkg/a/a.go:601; event 1 labeled size:exception dev; perm dev write
expect 1 1 "601 changed lines" "W3: size:exception by a non-maintainer still fails"
scenario; pr 1 main f1 false size:exception; files 1 pkg/a/a.go:601
event 1 labeled size:exception boss; event 1 unlabeled size:exception dev; event 1 labeled size:exception dev; perm boss admin; perm dev write
expect 1 1 "601 changed lines" "W3: re-added by a non-maintainer, the latest label event wins"
scenario; pr 1 main f1 false; files 1 pkg/a/a.go:500 go.sum:900 web/pnpm-lock.yaml:900 pkg/a/z.gen.go:900 web/src/api/schema.d.ts:900 pkg/a/testdata/g.json:900
expect 1 0 "pr-policy: ok (feature)" "W3: excluded files do not count"

# --- W4 WIP by class
scenario; pr 1 main f1 false; files 1 internal/store/migrations/0009_x.sql:10
pr 2 main f2 false; files 2 schema/proof.v1.json:5
expect 2 1 "shared" "W4: shared PR #2 fails while shared #1 is open"
expect 1 0 "pr-policy: ok (shared)" "W4: the older shared PR stays green"
scenario; pr 1 main f1 true; files 1 internal/store/migrations/0009_x.sql:10
pr 2 main f2 false; files 2 schema/proof.v1.json:5
expect 2 0 "pr-policy: ok (shared)" "W4: a draft PR is not counted"
scenario
for i in 1 2 3 4; do pr "$i" main "f$i" false; files "$i" "pkg/p$i/x.go:10"; done
expect 4 1 "feature" "W4: the 4th open feature PR fails"
expect 3 0 "pr-policy: ok (feature)" "W4: the 3rd feature PR stays green"
close 1
expect 4 0 "pr-policy: ok (feature)" "W4: after one feature PR closes, the re-run passes"
scenario; pr 1 main f1 false; files 1 pkg/engine/lint/a.go:10
pr 2 main f2 false; files 2 pkg/engine/lint/b.go:10 cmd/x/main.go:3
expect 2 1 "pkg/engine/lint" "W4: two feature PRs on pkg/engine/lint/: the later fails"
expect 1 0 "pr-policy: ok (feature)" "W4: the earlier one on the same package stays green"
scenario; pr 1 main f1 false; files 1 README.md:10 pkg/engine/plan/plan.go:2
expect 1 0 "pr-policy: ok (shared)" "W4: README.md + plan.go is classed shared"
scenario
for i in 1 2 3; do pr "$i" main "f$i" false; files "$i" "pkg/p$i/x.go:10"; done
for i in 4 5 6 7 8 9 10; do pr "$i" main "d$i" false; files "$i" "docs/d$i.md:10" ".ai/specs/s$i.md:1"; done
expect 9 0 "pr-policy: ok (docs)" "W4: 3 feature + 5 docs open, the 6th docs PR passes"
expect 10 1 "docs" "W4: the 7th docs PR fails"
scenario; pr 1 main f1 true; files 1 pkg/a/a.go:5000
expect 1 0 "pr-policy: ok (draft)" "W4: pr-policy on a draft is ok"

# --- W2 stacks
scenario; pr 1 main f1 false; pr 2 f1 f2 false; files 2 pkg/b/b.go:10
expect 2 1 "stacked PRs need the stack label" "W2: base != main without stack fails"
scenario; pr 1 main f1 false; pr 2 f1 f2 false stack; files 2 pkg/b/b.go:10; event 2 labeled stack dev; perm dev write
expect 2 1 "stacked PRs need the stack label" "W2: stack label by a non-maintainer is ignored"
scenario; pr 1 main f1 false; files 1 go.mod:2 pkg/a/a.go:10
pr 2 f1 f2 false stack; files 2 pkg/b/b.go:10; event 2 labeled stack boss; perm boss admin
expect 2 0 "pr-policy: ok (stack)" "W2: a labelled chain of 2 changing only code passes"
expect 1 0 "pr-policy: ok (feature)" "W2: the bottom PR may change go.mod"
scenario; perm boss admin; pr 1 main f1 false
for i in 2 3 4; do pr "$i" "f$((i - 1))" "f$i" false stack; event "$i" labeled stack boss; done
expect 4 1 "chain" "W2: a chain of 4 fails"
expect 3 0 "pr-policy: ok (stack)" "W2: a chain of 3 passes"
scenario; perm boss admin
pr 1 main f1 false; pr 2 f1 f2 false stack; event 2 labeled stack boss
pr 3 main f3 false; pr 4 f3 f4 false stack; event 4 labeled stack boss
expect 4 1 "second" "W2: a second open chain fails"
expect 2 0 "pr-policy: ok (stack)" "W2: the first chain stays green"
scenario; perm boss admin; pr 1 main f1 false; pr 2 f1 f2 false stack; files 2 go.mod:2; event 2 labeled stack boss
expect 2 1 "go.mod" "W2: a non-bottom layer changing go.mod fails"
scenario; perm boss admin; pr 2 gone f2 false stack; event 2 labeled stack boss
expect 2 1 "not the head of an open PR" "W2: base that is no open PR's head fails"
exit $fail
