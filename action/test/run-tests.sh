#!/usr/bin/env bash
# Tests the action scripts with a fake pgairlock binary and a fake gh. No network, no database.
# Usage: action/test/run-tests.sh
set -uo pipefail
here="$(cd "$(dirname "$0")" && pwd)"
scripts="$here/../scripts"
tmp="$(mktemp -d)"
trap 'rm -rf "$tmp"' EXIT
fails=0
ok() { echo "ok   $1"; }
bad() { echo "FAIL $1"; fails=$((fails + 1)); }
expect() { # name expected actual
  if [[ "$2" == "$3" ]]; then ok "$1"; else bad "$1 (want '$2', got '$3')"; fi
}
out_value() { grep "^$2=" "$1" | tail -n 1 | cut -d= -f2-; }

chmod +x "$here/fake-pgairlock" "$here/bin/gh"

# --- run.sh: records exit code and verdict, never fails on the verdict -------------------
# The pattern input needs bash >= 4 (globstar); GitHub's Linux runners have it.
if (( BASH_VERSINFO[0] < 4 )); then
  echo "skip run.sh pattern tests (bash ${BASH_VERSION} has no globstar)"
  verdicts=()
else
  verdicts=(red amber green)
fi
for v in ${verdicts[@]+"${verdicts[@]}"}; do
  o="$tmp/out-$v"; : > "$o"
  mkdir -p "$tmp/mig"; echo "CREATE INDEX i ON t (a);" > "$tmp/mig/V2__idx.sql"
  (cd "$tmp" && GITHUB_OUTPUT="$o" PGAIRLOCK_BIN="$here/fake-pgairlock" FAKE_VERDICT="$v" OUT_DIR="$tmp/res-$v" \
    INPUT_FILES="" INPUT_PATTERN="mig/**/*.sql" bash "$scripts/run.sh" > /dev/null)
  expect "run.sh $v: step succeeds" 0 $?
  want_code=0; [[ $v == red ]] && want_code=1; [[ $v == amber ]] && want_code=3
  expect "run.sh $v: exit-code" "$want_code" "$(out_value "$o" exit-code)"
  expect "run.sh $v: verdict" "$v" "$(out_value "$o" verdict)"
  expect "run.sh $v: markdown path" "$tmp/res-$v/proof.md" "$(out_value "$o" markdown)"
  expect "run.sh $v: sarif path" "$tmp/res-$v/pgairlock.sarif" "$(out_value "$o" sarif)"
  expect "run.sh $v: pattern expanded" "mig/V2__idx.sql" "$(cat "$tmp/res-$v/files.txt")"
done

# files input is split on whitespace and never glob-expanded
o="$tmp/out-files"; : > "$o"
(cd "$tmp" && GITHUB_OUTPUT="$o" PGAIRLOCK_BIN="$here/fake-pgairlock" OUT_DIR="$tmp/res-files" \
  INPUT_FILES=$'mig/V2__idx.sql\nmig/*.sql' INPUT_PATTERN="" bash "$scripts/run.sh" > /dev/null)
expect "run.sh files: literal names passed" $'mig/V2__idx.sql\nmig/*.sql' "$(cat "$tmp/res-files/files.txt")"

# a file name that looks like an option is refused (usage error)
o="$tmp/out-opt"; : > "$o"
(cd "$tmp" && GITHUB_OUTPUT="$o" PGAIRLOCK_BIN="$here/fake-pgairlock" OUT_DIR="$tmp/res-opt" \
  INPUT_FILES="--help" INPUT_PATTERN="" bash "$scripts/run.sh" > /dev/null 2>&1)
expect "run.sh option-like file name: usage exit code" 2 "$(out_value "$o" exit-code)"

# an output path that is not a directory is an environment error, never a verdict
o="$tmp/out-notdir"; : > "$o"; : > "$tmp/not-a-dir"
(cd "$tmp" && GITHUB_OUTPUT="$o" PGAIRLOCK_BIN="$here/fake-pgairlock" OUT_DIR="$tmp/not-a-dir" \
  INPUT_FILES="mig/V2__idx.sql" INPUT_PATTERN="" bash "$scripts/run.sh" > /dev/null 2>&1)
expect "run.sh output path is a file: environment exit code" 5 "$(out_value "$o" exit-code)"

# environment error without a proof
o="$tmp/out-env"; : > "$o"
(cd "$tmp" && GITHUB_OUTPUT="$o" PGAIRLOCK_BIN="$here/fake-pgairlock" FAKE_VERDICT=none FAKE_EXIT=5 OUT_DIR="$tmp/res-env" \
  INPUT_FILES="mig/V2__idx.sql" INPUT_PATTERN="" bash "$scripts/run.sh" > /dev/null)
expect "run.sh environment error: exit-code" 5 "$(out_value "$o" exit-code)"
expect "run.sh environment error: no markdown" "" "$(out_value "$o" markdown)"

# --- decide.sh: fail-on matrix --------------------------------------------------------------
decide() { EXIT_CODE="$1" INPUT_FAIL_ON="$2" bash "$scripts/decide.sh" > /dev/null 2>&1; echo $?; }
for row in "0 red 0" "1 red 1" "3 red 0" "0 amber 0" "1 amber 1" "3 amber 1" "1 never 0" "3 never 0" \
  "2 never 1" "4 never 1" "5 never 1" "5 red 1" "x red 1"; do
  read -r code mode want <<< "$row"
  expect "decide exit=$code fail-on=$mode" "$want" "$(decide "$code" "$mode")"
done
expect "decide rejects unknown fail-on" 1 "$(decide 0 sometimes)"

# --- comment.sh: one comment, updated by marker ------------------------------------------------
export PATH="$here/bin:$PATH"
log="$tmp/gh.log"
md="$here/../../pkg/proof/render/testdata/proof-red.md"
: > "$log"
FAKE_GH_LOG="$log" REPO=acme/shop PR_NUMBER=12 MARKDOWN_FILE="$md" bash "$scripts/comment.sh" > /dev/null
expect "comment: creates when no marked comment" "1" "$(grep -c '^api -X POST repos/acme/shop/issues/12/comments' "$log")"
if cmp -s "$md" "$log.body"; then ok "comment: body is the proof markdown"; else bad "comment: body is the proof markdown"; fi
: > "$log"
FAKE_GH_LOG="$log" FAKE_EXISTING_ID=987 REPO=acme/shop PR_NUMBER=12 MARKDOWN_FILE="$md" bash "$scripts/comment.sh" > /dev/null
expect "comment: updates the marked comment" "1" "$(grep -c '^api -X PATCH repos/acme/shop/issues/comments/987' "$log")"
expect "comment: no second comment" "0" "$(grep -c 'X POST' "$log")"
echo "no marker" > "$tmp/plain.md"
FAKE_GH_LOG="$log" REPO=acme/shop PR_NUMBER=12 MARKDOWN_FILE="$tmp/plain.md" bash "$scripts/comment.sh" > /dev/null 2>&1
expect "comment: refuses markdown without marker" 1 $?
FAKE_GH_LOG="$log" REPO='acme/shop;rm' PR_NUMBER=12 MARKDOWN_FILE="$md" bash "$scripts/comment.sh" > /dev/null 2>&1
expect "comment: refuses invalid repository" 1 $?

# --- resolve-binary.sh: local path and verified release ---------------------------------------
o="$tmp/out-bin"; : > "$o"
GITHUB_OUTPUT="$o" INPUT_BINARY_PATH="$here/fake-pgairlock" bash "$scripts/resolve-binary.sh"
expect "resolve: binary-path" "$here/fake-pgairlock" "$(out_value "$o" path)"

case "$(uname -s)/$(uname -m)" in
  Linux/x86_64) platform=linux_amd64 ;; Linux/aarch64 | Linux/arm64) platform=linux_arm64 ;;
  Darwin/arm64) platform=darwin_arm64 ;; *) platform=darwin_amd64 ;;
esac
rel="$tmp/release/v0.1.0"; mkdir -p "$rel" "$tmp/pkg"
cp "$here/fake-pgairlock" "$tmp/pkg/pgairlock"
tar -czf "$rel/pgairlock_0.1.0_${platform}.tar.gz" -C "$tmp/pkg" pgairlock
(cd "$rel" && { sha256sum "pgairlock_0.1.0_${platform}.tar.gz" 2>/dev/null || shasum -a 256 "pgairlock_0.1.0_${platform}.tar.gz"; } > checksums.txt)
o="$tmp/out-rel"; : > "$o"
GITHUB_OUTPUT="$o" RUNNER_TEMP="$tmp/rt" INPUT_VERSION=v0.1.0 PGAIRLOCK_RELEASE_BASE_URL="file://$tmp/release" \
  bash "$scripts/resolve-binary.sh" 2> /dev/null
expect "resolve: verified release extracted" "$tmp/rt/pgairlock-bin/pgairlock" "$(out_value "$o" path)"

echo "0000000000000000000000000000000000000000000000000000000000000000  pgairlock_0.1.0_${platform}.tar.gz" > "$rel/checksums.txt"
GITHUB_OUTPUT="$tmp/out-bad" RUNNER_TEMP="$tmp/rt2" INPUT_VERSION=v0.1.0 PGAIRLOCK_RELEASE_BASE_URL="file://$tmp/release" \
  bash "$scripts/resolve-binary.sh" > /dev/null 2>&1
expect "resolve: checksum mismatch fails" 1 $?
GITHUB_OUTPUT="$tmp/out-bad" INPUT_VERSION='v0.1.0;id' bash "$scripts/resolve-binary.sh" > /dev/null 2>&1
expect "resolve: malformed version fails" 1 $?

# --- action.yml: no expression interpolation inside run: --------------------------------------
if awk '/^ *run:/ { inrun = 1 } /^ *- name:/ { inrun = 0 } inrun && /\$\{\{/ { found = 1 } END { exit !found }' "$here/../action.yml"; then
  bad "action.yml: \${{ }} found inside run:"
else
  ok "action.yml: untrusted inputs reach scripts only through env"
fi

echo
if (( fails > 0 )); then echo "$fails failure(s)"; exit 1; fi
echo "all action tests passed"
