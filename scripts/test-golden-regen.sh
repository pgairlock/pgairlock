#!/usr/bin/env bash
# Tests scripts/golden-regen.sh: the maintainer allowlist, the test allowlist and the changed-path check on a scratch repo.
set -uo pipefail
root="$(cd "$(dirname "$0")/.." && pwd)"; g="$root/scripts/golden-regen.sh"
tmp="$(mktemp -d)"; trap 'rm -rf "$tmp"' EXIT; fail=0
expect() { local want="$1" name="$2"; shift 2; "$@" >/dev/null 2>&1; local got=$?
  if [[ ( $want == pass && $got == 0 ) || ( $want == fail && $got != 0 ) ]]; then echo "ok   $name"; else echo "FAIL $name"; fail=1; fi; }

expect pass "listed maintainer" "$g" allowed alice "bob, alice"
expect fail "unlisted actor" "$g" allowed mallory "bob,alice"
expect fail "substring of a listed login" "$g" allowed ali "alice"
expect fail "empty resolver list trusts nobody" "$g" allowed alice ""
expect pass "all tests" "$g" plan all
expect pass "two allowlisted tests" "$g" plan "TestDiffJSONGolden, TestMarkdownGolden"
expect fail "unknown test" "$g" plan TestUsageErrorsExit2
expect fail "regex smuggled into a test name" "$g" plan "TestDiffJSONGolden|.*"
expect fail "empty selection" "$g" plan " "
order="$("$g" plan TestDiffJSONGolden,TestSARIFGoldenAndSchema | cut -f1 | paste -sd' ' -)"
[[ "$order" == "./pkg/proof/render ./internal/cli" ]] && echo "ok   renderer goldens regenerate before the CLI goldens" || { echo "FAIL plan order: $order"; fail=1; }

repo() { rm -rf "$tmp/r"; mkdir -p "$tmp/r/internal/cli/testdata" "$tmp/r/pkg/proof/render/testdata" "$tmp/r/internal/cli/x"
  cd "$tmp/r" && git init -q && echo '{"a":1}' > internal/cli/testdata/g.json && echo '# p' > pkg/proof/render/testdata/p.md \
    && echo 'package cli' > internal/cli/cli.go && git add -A && git -c user.name=t -c user.email=t@t commit -qm init; }
check() { git add -A && "$g" check; }
repo; echo '{"a":1,"fix":"x"}' > internal/cli/testdata/g.json; echo '{"fix":"y"}' > internal/cli/testdata/new.json
expect pass "modified and added goldens" check
report="$("$g" report 1 all alice)"
[[ "$report" == *'only `fix` fields added'* ]] && echo "ok   report names the added JSON key" || { echo "FAIL report: $report"; fail=1; }
msg="$("$g" message all alice 7)"
[[ "$msg" == "test: regenerate g.json, new.json (maintainer-dispatched)"* && "$msg" == *"Dispatched-by: alice <7+alice@users.noreply.github.com>"* ]] \
  && echo "ok   commit message and trailer" || { echo "FAIL message: $msg"; fail=1; }
repo; echo '{"a":2}' > internal/cli/testdata/g.json; echo 'package cli // x' > internal/cli/cli.go
expect fail "a change outside testdata" check
repo; echo n > internal/cli/x/testdata.json
expect fail "a lookalike path outside the golden directories" check
repo; mkdir -p pkg/engine/attack/a/testdata && echo n > pkg/engine/attack/a/testdata/o.sql
expect fail "another testdata directory (attack oracle)" check
repo; git rm -q pkg/proof/render/testdata/p.md
expect fail "a deleted golden" check
repo; ln -s /etc/passwd internal/cli/testdata/link.json
expect fail "a symlink" check
repo; chmod +x internal/cli/testdata/g.json
expect fail "a mode change" check
repo
expect pass "nothing changed" check
exit $fail
