#!/usr/bin/env bash
# Tests scripts/check-gates.sh with temporary Git repositories and a fake `gh` on PATH (no network).
set -uo pipefail
root="$(cd "$(dirname "$0")/.." && pwd)"
tmp="$(mktemp -d)"; trap 'rm -rf "$tmp"' EXIT
unset GIT_DIR GIT_WORK_TREE GIT_INDEX_FILE GIT_COMMON_DIR
cat > "$tmp/gh" <<'GH'
#!/usr/bin/env bash
[[ "$1" == "api" ]] || { echo "unexpected gh call: $*" >&2; exit 9; }
[[ -f "$FAKE_EVENTS" ]] || { echo "gh: Not Found (HTTP 404)" >&2; exit 1; }
cat "$FAKE_EVENTS"
GH
chmod +x "$tmp/gh"
export PATH="$tmp:$PATH"
fail=0
export RESOLVERS='maint-a, maint-b'

repo="$tmp/repo"
mkdir -p "$repo"; cd "$repo" || exit 1
git init -q -b main
git config user.name 'Gate Test'; git config user.email 'gate-test@example.invalid'; git config commit.gpgsign false
for f in pkg/engine/attack/atk003/{decide.go,decide_test.go,attack.go,bad.sql,good.sql,doc.md,invariant.go} \
  pkg/engine/attack/atk003/testdata/in.sql pkg/engine/lint/rules/pga001/{bad.sql,good.sql,rule.go} \
  lab/regression/a.sql lab/gallery/railway/{case.yaml,V1__incident.sql} lab/gallery/railway/queries/q1.sql README.md; do
  mkdir -p "$(dirname "$f")"; printf 'x\n' > "$f"
done
git add -A; git -c core.hooksPath=/dev/null commit -q -m 'test: base'
base="$(git rev-parse HEAD)"

# branch <name> <shell commands run on a fresh branch from base>; prints the head SHA
branch() {
  git checkout -q -b "$1" "$base" && eval "$2" && git add -A && git -c core.hooksPath=/dev/null commit -q --allow-empty -m "test: $1" \
    && git rev-parse HEAD && git checkout -q main
}
# events <file> <event:label:actor>...
events() { local f="$1"; shift
  printf '%s\n' "$@" | jq -R 'split(":") | {event: .[0], label: {name: .[1]}, actor: {login: .[2]}}' | jq -s . > "$f"; }
# case_ <pass|fail> <name> <head> [<pr> <repo>]
case_() {
  local want="$1" name="$2" got; shift 2
  bash "$root/scripts/check-gates.sh" "$base" "$@" > "$tmp/out" 2>&1; got=$?
  if [[ ( $want == pass && $got == 0 ) || ( $want == fail && $got == 1 ) ]]; then echo "ok   $name"
  else echo "FAIL $name (exit $got)"; cat "$tmp/out"; fail=1; fi
}
export FAKE_EVENTS="$tmp/none.json"

h="$(branch modify-decide 'printf "y\n" >> pkg/engine/attack/atk003/decide.go')"
case_ fail "modify an existing decide.go" "$h"
case_ pass "add a new attack package" "$(branch add-new 'mkdir -p pkg/engine/attack/atk999 pkg/engine/lint/rules/pga999 && printf "x\n" > pkg/engine/attack/atk999/bad.sql && printf "x\n" > pkg/engine/attack/atk999/decide.go && printf "x\n" > pkg/engine/lint/rules/pga999/good.sql')"
case_ fail "delete a lint good.sql" "$(branch delete-lint 'git rm -q pkg/engine/lint/rules/pga001/good.sql')"
case_ fail "rename a regression file" "$(branch rename-regression 'git mv lab/regression/a.sql lab/regression/b.sql')"
case_ fail "rename a regression file out of the tree" "$(branch rename-out 'git mv lab/regression/a.sql a.sql')"
case_ fail "modify an attack bad.sql" "$(branch modify-bad 'printf "y\n" >> pkg/engine/attack/atk003/bad.sql')"
case_ fail "modify an attack doc.md" "$(branch modify-doc 'printf "y\n" >> pkg/engine/attack/atk003/doc.md')"
case_ fail "modify an invariant" "$(branch modify-invariant 'printf "y\n" >> pkg/engine/attack/atk003/invariant.go')"
case_ fail "modify testdata" "$(branch modify-testdata 'printf "y\n" >> pkg/engine/attack/atk003/testdata/in.sql')"
case_ fail "modify a lint bad.sql" "$(branch modify-lint-bad 'printf "y\n" >> pkg/engine/lint/rules/pga001/bad.sql')"
case_ fail "change the mode of a gate" "$(branch chmod-gate 'chmod +x pkg/engine/attack/atk003/decide.go')"
case_ fail "replace a gate with a symlink" "$(branch symlink-gate 'rm pkg/engine/attack/atk003/good.sql && ln -s bad.sql pkg/engine/attack/atk003/good.sql')"
case_ fail "add a file under lab/regression only after deleting one" "$(branch swap-regression 'git rm -q lab/regression/a.sql && mkdir -p lab/regression && printf "x\n" > lab/regression/c.sql')"
case_ pass "edit implementation next to the gates" "$(branch edit-impl 'printf "y\n" >> pkg/engine/attack/atk003/attack.go && printf "y\n" >> pkg/engine/attack/atk003/decide_test.go && printf "y\n" >> pkg/engine/lint/rules/pga001/rule.go')"
case_ pass "add a regression file" "$(branch add-regression 'printf "x\n" > lab/regression/new.sql')"
# Issue #246: lab/gallery/<case>/ is sealed once it exists at the merge base; a new case directory passes.
case_ pass "add a new gallery case directory" "$(branch gallery-new 'mkdir -p lab/gallery/newcase/queries && printf "x\n" > lab/gallery/newcase/case.yaml && printf "x\n" > lab/gallery/newcase/queries/q1.sql')"
gal_add="$(branch gallery-add 'printf "x\n" > lab/gallery/railway/U1__incident.sql')"
case_ fail "add a file to an existing gallery case" "$gal_add"
case_ fail "add a nested file to an existing gallery case" "$(branch gallery-add-nested 'printf "x\n" > lab/gallery/railway/queries/q2.sql')"
case_ fail "add a file to an existing gallery case spelled in another case" "$(branch gallery-add-case 'mkdir -p lab/gallery/Railway && printf "x\n" > lab/gallery/Railway/extra.sql')"
gal_mod="$(branch gallery-modify 'printf "y\n" >> lab/gallery/railway/case.yaml')"
case_ fail "modify a gallery case file" "$gal_mod"
case_ fail "delete a gallery case" "$(branch gallery-delete 'git rm -q -r lab/gallery/railway')"
case_ fail "rename a gallery case" "$(branch gallery-rename 'git mv lab/gallery/railway lab/gallery/railway2')"
case_ fail "add a file directly under lab/gallery" "$(branch gallery-top 'printf "x\n" > lab/gallery/index.yaml')"
case_ fail "add a non-ASCII gallery case" "$(branch gallery-unicode 'mkdir -p lab/gallery/ra$(printf "\xc5\xbf")lway && printf "x\n" > lab/gallery/ra$(printf "\xc5\xbf")lway/case.yaml')"
# The base branch moved on and changed a gate; the PR did not touch it (three-dot diff).
side="$(branch side 'printf "z\n" >> README.md')"
git checkout -q main; printf 'y\n' >> pkg/engine/attack/atk003/decide.go; git -c core.hooksPath=/dev/null commit -q -am 'test: main moves'
newbase="$(git rev-parse HEAD)"
if bash "$root/scripts/check-gates.sh" "$newbase" "$side" > "$tmp/out" 2>&1; then echo "ok   base moved on, PR does not touch gates"
else echo "FAIL base moved on, PR does not touch gates"; cat "$tmp/out"; fail=1; fi

# Maintainer exception: label gate-change whose latest labeled/unlabeled event is by a resolver.
events "$tmp/ok.json" labeled:gate-change:maint-b
FAKE_EVENTS="$tmp/ok.json" case_ pass "gate-change by a resolver" "$h" 7 o/r
# Review of #290: a case merged under a case-variant root (Lab/Gallery/) is sealed too. Built with
# plumbing so a case-insensitive file system cannot merge the two roots in the work tree.
git checkout -q main
blob="$(printf 'x\n' | git hash-object -w --stdin)"
git read-tree "$base"
git update-index --add --cacheinfo "100644,$blob,Lab/Gallery/sealed/case.yaml"
variant_base="$(git commit-tree "$(git write-tree)" -p "$base" -m 'test: case-variant gallery root')"
git update-index --add --cacheinfo "100644,$blob,Lab/Gallery/sealed/extra.sql"
variant_head="$(git commit-tree "$(git write-tree)" -p "$variant_base" -m 'test: add to the case-variant case')"
git read-tree "$base"
bash "$root/scripts/check-gates.sh" "$variant_base" "$variant_head" > "$tmp/out" 2>&1
if [[ $? == 1 ]]; then echo "ok   add a file to a case sealed under a case-variant root"
else echo "FAIL add a file to a case sealed under a case-variant root"; cat "$tmp/out"; fail=1; fi

# Review of #290: the bare root as a file or symlink (on a base without a gallery), and a symlink inside a
# new case, are never a new case.
git checkout -q main; git read-tree "$base"; git rm -q -r --cached lab/gallery >/dev/null
nogal="$(git commit-tree "$(git write-tree)" -p "$base" -m 'test: base without a gallery')"
for spec in "$nogal:lab/gallery:120000:root symlink" "$nogal:lab/gallery:100644:root file" "$base:lab/gallery/newcase/case.yaml:120000:symlink in a new case"; do
  IFS=: read -r gbase gpath gmode gname <<<"$spec"
  git read-tree "$gbase"
  git update-index --add --cacheinfo "$gmode,$blob,$gpath"
  ghead="$(git commit-tree "$(git write-tree)" -p "$gbase" -m "test: $gname")"
  bash "$root/scripts/check-gates.sh" "$gbase" "$ghead" > "$tmp/out" 2>&1
  if [[ $? == 1 ]]; then echo "ok   gallery $gname needs the label"
  else echo "FAIL gallery $gname needs the label"; cat "$tmp/out"; fail=1; fi
done
git read-tree "$base"

FAKE_EVENTS="$tmp/ok.json" case_ pass "gallery case change with gate-change by a resolver" "$gal_mod" 7 o/r
FAKE_EVENTS="$tmp/ok.json" case_ pass "gallery case addition with gate-change by a resolver" "$gal_add" 7 o/r
FAKE_EVENTS="$tmp/none.json" case_ fail "gallery case change without the label" "$gal_mod" 7 o/r
events "$tmp/other.json" labeled:gate-change:some-agent
FAKE_EVENTS="$tmp/other.json" case_ fail "gate-change by a non-resolver" "$h" 7 o/r
events "$tmp/relabel.json" labeled:gate-change:maint-a labeled:gate-change:some-agent
FAKE_EVENTS="$tmp/relabel.json" case_ fail "gate-change last added by a non-resolver" "$h" 7 o/r
events "$tmp/removed.json" labeled:gate-change:maint-a unlabeled:gate-change:maint-a
FAKE_EVENTS="$tmp/removed.json" case_ fail "gate-change removed" "$h" 7 o/r
events "$tmp/wrong.json" labeled:needs-human:maint-a
FAKE_EVENTS="$tmp/wrong.json" case_ fail "another label by a resolver" "$h" 7 o/r
RESOLVERS='' FAKE_EVENTS="$tmp/ok.json" case_ fail "empty resolver list trusts nobody" "$h" 7 o/r
RESOLVERS='maint-bb' FAKE_EVENTS="$tmp/ok.json" case_ fail "resolver match is exact" "$h" 7 o/r
FAKE_EVENTS="$tmp/missing.json" case_ fail "events API failure" "$h" 7 o/r
case_ fail "violation without a PR to check labels" "$h"

# Usage and fail-closed errors.
bash "$root/scripts/check-gates.sh" "$base" > /dev/null 2>&1; got=$?
if [[ $got == 2 ]]; then echo "ok   usage error"; else echo "FAIL usage error (exit $got)"; fail=1; fi
case_ fail "unknown head SHA" 1111111111111111111111111111111111111111
exit $fail
