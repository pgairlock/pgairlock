#!/usr/bin/env bash
# Tests the GitLab CI template scripts with a fake pgairlock and a fake curl. No network, no database.
# Usage: gitlab/test/run-tests.sh
# shellcheck disable=SC2016 # expected Markdown holds literal backticks
set -uo pipefail
here="$(cd "$(dirname "$0")" && pwd)"
scripts="$here/../scripts"
fx="$here/fixtures"
root="$(cd "$here/../.." && pwd)"
tmp="$(mktemp -d)"
trap 'rm -rf "$tmp"' EXIT
fails=0
ok() { echo "ok   $1"; }
bad() { echo "FAIL $1"; fails=$((fails + 1)); }
expect() { # name expected actual
  if [[ "$2" == "$3" ]]; then ok "$1"; else bad "$1 (want '$2', got '$3')"; fi
}
chmod +x "$here/fake-pgairlock" "$here/bin/curl" 2> /dev/null || true

# These also run in the build/unit CI job through go test ./....
(cd "$root" && go test ./gitlab/test -count=1) || bad "template structure and embedded scripts"

# --- codequality.sh: lint envelope -> GitLab Code Quality report ----------------------------
cq="$tmp/cq.json"
bash "$scripts/codequality.sh" "$fx/lint-findings.json" migrations flyway > "$cq" 2> "$tmp/cq.err"
expect "codequality: converts a lint envelope" 0 $?
expect "codequality: one JSON array" array "$(jq -r 'type' "$cq" 2> /dev/null)"
expect "codequality: ignored findings are left out" 5 "$(jq 'length' "$cq" 2> /dev/null)"
expect "codequality: every entry has the required fields" true "$(jq 'all(.[]; (.description | type == "string" and length > 0)
  and (.check_name | type == "string") and (.fingerprint | test("^[0-9a-f]{64}$"))
  and (.severity | IN("info", "minor", "major", "critical", "blocker"))
  and (.location.path | type == "string" and length > 0) and (.location.lines.begin | type == "number" and . >= 1))' "$cq" 2> /dev/null)"
expect "codequality: error is critical" critical "$(jq -r '.[0].severity' "$cq" 2> /dev/null)"
expect "codequality: warning is minor" minor "$(jq -r '.[1].severity' "$cq" 2> /dev/null)"
expect "codequality: check_name is the rule" PGA007 "$(jq -r '.[0].check_name' "$cq" 2> /dev/null)"
expect "codequality: description has rule, message and fix" \
  "PGA007: CREATE INDEX CONCURRENTLY in a transactional file fails with 25001. Fix: move the statement to its own file whose first line is -- pgairlock:no-transaction" \
  "$(jq -r '.[0].description' "$cq" 2> /dev/null)"
expect "codequality: line kept" 3 "$(jq '.[0].location.lines.begin' "$cq" 2> /dev/null)"
expect "codequality: line 0 becomes 1" 1 "$(jq '.[1].location.lines.begin' "$cq" 2> /dev/null)"
expect "codequality: ./ prefix stripped" migrations/V5__col.sql "$(jq -r '.[1].location.path' "$cq" 2> /dev/null)"
expect "codequality: tool-level finding points at the fallback path" migrations "$(jq -r '.[3].location.path' "$cq" 2> /dev/null)"
expect "codequality: finding without a file points at the fallback path" migrations "$(jq -r '.[4].location.path' "$cq" 2> /dev/null)"
expect "codequality: fingerprints are unique (same message twice)" 5 "$(jq '[.[].fingerprint] | unique | length' "$cq" 2> /dev/null)"
# Fingerprints ignore the line, so a finding keeps its identity when lines above it move.
sed 's/"line": 3/"line": 30/' "$fx/lint-findings.json" > "$tmp/moved.json"
bash "$scripts/codequality.sh" "$tmp/moved.json" migrations flyway > "$tmp/cq-moved.json" 2> /dev/null
expect "codequality: fingerprint stable when the line moves" "$(jq -r '.[0].fingerprint' "$cq" 2> /dev/null)" "$(jq -r '.[0].fingerprint' "$tmp/cq-moved.json" 2> /dev/null)"
bash "$scripts/codequality.sh" "$fx/lint-clean.json" migrations > "$tmp/cq-clean.json" 2> /dev/null
expect "codequality: no findings is an empty array" "[]" "$(jq -c . "$tmp/cq-clean.json" 2> /dev/null)"
CI_PROJECT_DIR=/builds/acme/shop bash "$scripts/codequality.sh" <(sed 's#"migrations/V4__idx.sql"#"/builds/acme/shop/migrations/V4__idx.sql"#' "$fx/lint-findings.json") migrations > "$tmp/cq-abs.json" 2> /dev/null
expect "codequality: absolute path under the project made relative" migrations/V4__idx.sql "$(jq -r '.[0].location.path' "$tmp/cq-abs.json" 2> /dev/null)"
# Fail closed: an error envelope, garbage, two documents or a missing file produce no report.
printf 'not json {' > "$tmp/garbage.json"
cat "$fx/lint-clean.json" "$fx/lint-clean.json" > "$tmp/two.json"
for c in "error envelope:$fx/lint-error.json" "garbage:$tmp/garbage.json" "two documents:$tmp/two.json" "missing file:$tmp/nope.json"; do
  name="${c%%:*}"; f="${c#*:}"
  bash "$scripts/codequality.sh" "$f" migrations > "$tmp/cq-bad.json" 2> /dev/null
  expect "codequality: $name fails" 1 $?
  expect "codequality: $name writes nothing" "" "$(cat "$tmp/cq-bad.json")"
done

# --- body.sh: the merge request note --------------------------------------------------------
marker="<!-- pgairlock-proof -->"
md_red="$root/pkg/proof/render/testdata/proof-red.md"
md_green="$root/pkg/proof/render/testdata/proof-green.md"
printf 'migrations/V4__idx.sql\t%s\nmigrations/V3`<img src=x>`.sql\t%s\n' "$md_red" "$md_green" > "$tmp/proofs.tsv"
CI_JOB_URL=https://gitlab.example.com/acme/shop/-/jobs/42 bash "$scripts/body.sh" "$tmp/proofs.tsv" "$fx/lint-findings.json" > "$tmp/note.md"
expect "body: builds the note" 0 $?
expect "body: first line is the marker" "$marker" "$(head -n 1 "$tmp/note.md")"
expect "body: the marker appears once" 1 "$(grep -c -F "$marker" "$tmp/note.md")"
expect "body: red proof included" 1 "$(grep -c 'RED: do not approve' "$tmp/note.md")"
expect "body: green proof included" 1 "$(grep -c 'GREEN: evidence holds' "$tmp/note.md")"
expect "body: file heading" 1 "$(grep -c -F '#### `migrations/V4__idx.sql`' "$tmp/note.md")"
expect "body: untrusted file name reduced to safe characters" 1 "$(grep -c -F '#### `migrations/V3__img_src_x__.sql`' "$tmp/note.md")"
expect "body: no raw HTML from a file name" 0 "$(grep -c '<img' "$tmp/note.md")"
expect "body: lint summary per rule (error)" 1 "$(grep -c -x -- '- PGA007 error: 1' "$tmp/note.md")"
expect "body: lint summary per rule (warning)" 1 "$(grep -c -x -- '- PGA002 warning: 2' "$tmp/note.md")"
expect "body: ignored findings not counted" 0 "$(grep -c 'PGA001' "$tmp/note.md")"
expect "body: job link" 1 "$(grep -c -F 'https://gitlab.example.com/acme/shop/-/jobs/42' "$tmp/note.md")"
CI_JOB_URL='https://x.example/a)<script>' bash "$scripts/body.sh" "$tmp/proofs.tsv" "$fx/lint-clean.json" > "$tmp/note2.md"
expect "body: odd job URL left out" 0 "$(grep -c 'script' "$tmp/note2.md")"
expect "body: no lint findings" 1 "$(grep -c -x -- '- None.' "$tmp/note2.md")"
PGAIRLOCK_NOTE_MAX_BYTES=300 bash "$scripts/body.sh" "$tmp/proofs.tsv" "$fx/lint-clean.json" > "$tmp/note3.md"
expect "body: truncated note keeps the marker" "$marker" "$(head -n 1 "$tmp/note3.md")"
expect "body: truncated note says so" 1 "$(grep -c 'Truncated' "$tmp/note3.md")"
echo "no marker" > "$tmp/plain.md"
printf 'migrations/V4__idx.sql\t%s\n' "$tmp/plain.md" > "$tmp/proofs-bad.tsv"
bash "$scripts/body.sh" "$tmp/proofs-bad.tsv" "" > "$tmp/note-bad.md" 2> /dev/null
expect "body: refuses a proof without the marker" 1 $?
expect "body: refusal prints nothing" "" "$(cat "$tmp/note-bad.md")"
: > "$tmp/proofs-empty.tsv"
bash "$scripts/body.sh" "$tmp/proofs-empty.tsv" "" > /dev/null 2>&1
expect "body: refuses an empty proof list" 1 $?

# --- note.sh: one merge request note, updated in place --------------------------------------
export PATH="$here/bin:$PATH"
clog="$tmp/curl.log"
gl=(CI_API_V4_URL=https://gitlab.example.com/api/v4 CI_PROJECT_ID=12 CI_MERGE_REQUEST_IID=3)
: > "$clog"
env FAKE_CURL_LOG="$clog" "${gl[@]}" bash "$scripts/note.sh" "$tmp/note.md" > "$tmp/note.out"
expect "note: no token is not an error" 0 $?
expect "note: no token, no API call" 0 "$(wc -l < "$clog" | tr -d ' ')"
expect "note: no token says where the proof is" 1 "$(grep -c 'PGAIRLOCK_GITLAB_TOKEN is not set' "$tmp/note.out")"
: > "$clog"
env FAKE_CURL_LOG="$clog" PGAIRLOCK_GITLAB_TOKEN=glpat-secret "${gl[@]}" bash "$scripts/note.sh" "$tmp/note.md" > /dev/null
expect "note: creates when no note is marked" 1 "$(grep -c '^POST https://gitlab.example.com/api/v4/projects/12/merge_requests/3/notes$' "$clog")"
if cmp -s "$tmp/note.md" "$clog.body"; then ok "note: body is the note file"; else bad "note: body is the note file"; fi
expect "note: token sent in a header file" "PRIVATE-TOKEN: glpat-secret" "$(cat "$clog.header")"
expect "note: token never on the command line" 0 "$(grep -c 'glpat' "$clog")"
# Page 1: 100 notes by others (one with the marker, one system note); page 2: ours.
jq -n --arg m "$marker" '[range(100) | {id: (1000 + .), system: false, author: {id: 99}, body: "hi"}]
  | .[5].body = ($m + " theirs") | .[6] = {id: 1006, system: true, author: {id: 7}, body: ($m + " system")}' > "$tmp/page1.json"
jq -n --arg m "$marker" '[{id: 2001, system: false, author: {id: 7}, body: ($m + "\nold proof")}]' > "$tmp/page2.json"
: > "$clog"
env FAKE_CURL_LOG="$clog" FAKE_NOTES_PAGE1="$tmp/page1.json" FAKE_NOTES_PAGE2="$tmp/page2.json" PGAIRLOCK_GITLAB_TOKEN=t "${gl[@]}" \
  bash "$scripts/note.sh" "$tmp/note.md" > /dev/null
expect "note: updates our marked note (second page)" 1 "$(grep -c '^PUT https://gitlab.example.com/api/v4/projects/12/merge_requests/3/notes/2001$' "$clog")"
expect "note: no second note" 0 "$(grep -c '^POST' "$clog")"
: > "$clog"
env FAKE_CURL_LOG="$clog" FAKE_NOTES_PAGE1="$tmp/page1.json" PGAIRLOCK_GITLAB_TOKEN=t "${gl[@]}" bash "$scripts/note.sh" "$tmp/note.md" > /dev/null
expect "note: another user's or a system note with the marker is not taken over" 1 "$(grep -c '^POST' "$clog")"
env FAKE_CURL_LOG="$clog" PGAIRLOCK_GITLAB_TOKEN=t "${gl[@]}" bash "$scripts/note.sh" "$tmp/plain.md" > /dev/null 2>&1
expect "note: refuses a body without the marker" 1 $?
env FAKE_CURL_LOG="$clog" PGAIRLOCK_GITLAB_TOKEN=t CI_API_V4_URL=https://gitlab.example.com/api/v4 CI_PROJECT_ID=12 CI_MERGE_REQUEST_IID='3;x' \
  bash "$scripts/note.sh" "$tmp/note.md" > /dev/null 2>&1
expect "note: refuses an invalid merge request iid" 1 $?
env FAKE_CURL_LOG="$clog" FAKE_CURL_FAIL=write PGAIRLOCK_GITLAB_TOKEN=t "${gl[@]}" bash "$scripts/note.sh" "$tmp/note.md" > /dev/null 2>&1
expect "note: a failed write fails" 1 $?
: > "$clog"
env FAKE_CURL_LOG="$clog" PGAIRLOCK_GITLAB_TOKEN=t CI_API_V4_URL=https://gitlab.example.com/api/v4 CI_PROJECT_ID=12 CI_MERGE_REQUEST_IID= \
  bash "$scripts/note.sh" "$tmp/note.md" > /dev/null
expect "note: outside a merge request pipeline it is skipped" "0 0" "$? $(wc -l < "$clog" | tr -d ' ')"

# --- decide.sh: fail_on matrix (same as the GitHub Action) ----------------------------------
decide() { EXIT_CODE="$1" PGAIRLOCK_FAIL_ON="$2" bash "$scripts/decide.sh" > /dev/null 2>&1; echo $?; }
for row in "0 red 0" "1 red 1" "3 red 0" "0 amber 0" "1 amber 1" "3 amber 1" "1 never 0" "3 never 0" \
  "2 never 1" "4 never 1" "5 never 1" "5 red 1" "x red 1"; do
  read -r code mode want <<< "$row"
  expect "decide exit=$code fail_on=$mode" "$want" "$(decide "$code" "$mode")"
done
expect "decide rejects unknown fail_on" 1 "$(decide 0 sometimes)"

# --- resolve-binary.sh: local path and verified release -------------------------------------
expect "resolve: binary_path" "$here/fake-pgairlock" "$(PGAIRLOCK_BINARY_PATH="$here/fake-pgairlock" bash "$scripts/resolve-binary.sh")"
case "$(uname -s)/$(uname -m)" in
  Linux/x86_64) platform=linux_amd64 ;; Linux/aarch64 | Linux/arm64) platform=linux_arm64 ;;
  Darwin/arm64) platform=darwin_arm64 ;; *) platform=darwin_amd64 ;;
esac
rel="$tmp/release/v0.1.0"; mkdir -p "$rel" "$tmp/pkg"
cp "$here/fake-pgairlock" "$tmp/pkg/pgairlock"
tar -czf "$rel/pgairlock_0.1.0_${platform}.tar.gz" -C "$tmp/pkg" pgairlock
(cd "$rel" && { sha256sum "pgairlock_0.1.0_${platform}.tar.gz" 2> /dev/null || shasum -a 256 "pgairlock_0.1.0_${platform}.tar.gz"; } > checksums.txt)
mkdir -p "$tmp/rt" "$tmp/rt2"
got="$(PATH="${PATH#"$here/bin:"}" PGAIRLOCK_WORK_DIR="$tmp/rt" PGAIRLOCK_VERSION=v0.1.0 PGAIRLOCK_RELEASE_BASE_URL="file://$tmp/release" \
  bash "$scripts/resolve-binary.sh" 2> /dev/null)"
expect "resolve: verified release extracted" "$tmp/rt/bin/pgairlock" "$got"
echo "0000000000000000000000000000000000000000000000000000000000000000  pgairlock_0.1.0_${platform}.tar.gz" > "$rel/checksums.txt"
PATH="${PATH#"$here/bin:"}" PGAIRLOCK_WORK_DIR="$tmp/rt2" PGAIRLOCK_VERSION=v0.1.0 PGAIRLOCK_RELEASE_BASE_URL="file://$tmp/release" \
  bash "$scripts/resolve-binary.sh" > /dev/null 2>&1
expect "resolve: checksum mismatch fails" 1 $?
PGAIRLOCK_VERSION='v0.1.0;id' bash "$scripts/resolve-binary.sh" > /dev/null 2>&1
expect "resolve: malformed version fails" 1 $?
bash "$scripts/resolve-binary.sh" > /dev/null 2>&1
expect "resolve: neither version nor binary_path fails" 1 $?

# --- job.sh: the whole job with the fake binary and a merge request diff -------------------
repo="$tmp/repo"
mkdir -p "$repo/migrations" "$repo/docs"
(
  cd "$repo" && git init -q -b main && git config user.email t@example.com && git config user.name t
  echo "CREATE TABLE t (id int);" > migrations/V1__init.sql && echo base > README.md
  git add . && git commit -q -m base
) || bad "job: test repository"
base_sha="$(git -C "$repo" rev-parse HEAD)"
(
  cd "$repo" || exit 1
  cp "$root/action/test/fixtures/red/V4__idx.sql" migrations/V4__idx.sql
  echo "-- docs" > docs/example.sql && echo changed > README.md
  git rm -q migrations/V1__init.sql # a deleted migration is not selected
  git add migrations/V4__idx.sql docs README.md && git commit -q -m change
)
jlog="$tmp/job.log"
runjob() { # name, then NAME=value overrides; sets jrc and jout
  local name="$1"; shift
  jout="$tmp/job-$name"
  : > "$jlog"; : > "$clog"
  (cd "$repo" && env FAKE_LOG="$jlog" FAKE_CURL_LOG="$clog" PGAIRLOCK_LAB=external PGAIRLOCK_BINARY_PATH="$here/fake-pgairlock" \
    PGAIRLOCK_OUT_DIR="$jout" CI_PROJECT_DIR="$repo" CI_MERGE_REQUEST_DIFF_BASE_SHA="$base_sha" "${gl[@]}" \
    PGAIRLOCK_MIGRATIONS='migrations/**/*.sql' "$@" bash "$scripts/job.sh" > "$tmp/job-$name.out" 2>&1)
  jrc=$?
}
runjob red FAKE_VERDICTS="V4__idx.sql=red" FAKE_LINT=lint-findings FAKE_LINT_EXIT=1 PGAIRLOCK_GITLAB_TOKEN=t PGAIRLOCK_BUDGET=500 PGAIRLOCK_PG_VERSION=17
expect "job red: fails" 1 "$jrc"
expect "job red: exit-code recorded" 1 "$(cat "$jout/exit-code")"
expect "job red: only the added migration is selected" "lint --json -- migrations/V4__idx.sql" "$(grep '^lint' "$jlog")"
expect "job red: rehearses it with pg-version and budget" 1 "$(grep -c -F -- "rehearse --json --file migrations/V4__idx.sql --pg-version 17 --budget 500 --out $jout/proof-1.json" "$jlog")"
expect "job red: Code Quality report written" 5 "$(jq length "$jout/gl-code-quality-report.json")"
expect "job red: note starts with the marker" "$marker" "$(head -n 1 "$jout/note.md")"
expect "job red: note posted before failing" 1 "$(grep -c '^POST' "$clog")"
if cmp -s "$jout/note.md" "$clog.body"; then ok "job red: posted body is the note"; else bad "job red: posted body is the note"; fi

runjob green FAKE_VERDICT=green
expect "job green: passes" 0 "$jrc"
expect "job green: note built" "$marker" "$(head -n 1 "$jout/note.md")"
expect "job green: no token, no API call" 0 "$(wc -l < "$clog" | tr -d ' ')"
expect "job green: empty Code Quality report" "[]" "$(jq -c . "$jout/gl-code-quality-report.json")"

runjob amber-red FAKE_VERDICT=amber PGAIRLOCK_FAIL_ON=red
expect "job amber, fail_on red: passes" 0 "$jrc"
runjob amber-amber FAKE_VERDICT=amber PGAIRLOCK_FAIL_ON=amber
expect "job amber, fail_on amber: fails" 1 "$jrc"
runjob red-never FAKE_VERDICT=red PGAIRLOCK_FAIL_ON=never
expect "job red, fail_on never: passes" 0 "$jrc"
runjob badfailon PGAIRLOCK_FAIL_ON=sometimes
expect "job: unknown fail_on fails" 1 "$jrc"

runjob nochange PGAIRLOCK_MIGRATIONS='db/**/*.sql' PGAIRLOCK_FAIL_ON=never
expect "job no changed migration: fails" 1 "$jrc"
expect "job no changed migration: usage exit-code" 2 "$(cat "$jout/exit-code")"
expect "job no changed migration: nothing rehearsed" 0 "$(grep -c '^rehearse' "$jlog")"
runjob nobase CI_MERGE_REQUEST_DIFF_BASE_SHA=
expect "job without a merge request base: usage exit-code" 2 "$(cat "$jout/exit-code")"

runjob files PGAIRLOCK_FILES=$'migrations/V3__col.sql\nmigrations/V4__idx.sql migrations/U4__idx.sql' FAKE_VERDICTS="V4__idx.sql=red V3__col.sql=green"
expect "job files: two forward files rehearsed" 2 "$(grep -c '^rehearse' "$jlog")"
expect "job files: undo file paired" 1 "$(grep -c -F -- '--file migrations/V4__idx.sql --undo migrations/U4__idx.sql' "$jlog")"
expect "job files: worst verdict wins" 1 "$(cat "$jout/exit-code")"
expect "job files: both proofs in one note" 2 "$(grep -c '^#### ' "$jout/note.md")"
# Review of #309: an undo file pairs with the forward file in the same directory, not by name alone.
runjob dirs PGAIRLOCK_FILES=$'a/V2__change.sql\nb/V2__change.sql\na/U2__change.sql\nb/U2__change.sql'
expect "job undo in another directory: a pairs with a" 1 "$(grep -c -F -- '--file a/V2__change.sql --undo a/U2__change.sql' "$jlog")"
expect "job undo in another directory: b pairs with b" 1 "$(grep -c -F -- '--file b/V2__change.sql --undo b/U2__change.sql' "$jlog")"
# Review of #309: an unchanged sibling undo file in the checkout is used too.
printf 'CREATE TABLE u5 (id int);\n' > "$repo/migrations/V5__u.sql"; printf 'DROP TABLE u5;\n' > "$repo/migrations/U5__u.sql"
runjob unchangedundo PGAIRLOCK_FILES="migrations/V5__u.sql"
expect "job unchanged sibling undo is used" 1 "$(grep -c -F -- '--file migrations/V5__u.sql --undo migrations/U5__u.sql' "$jlog")"
rm -f "$repo/migrations/V5__u.sql" "$repo/migrations/U5__u.sql"
# Review of #309: undo files are not linted as forward migrations.
runjob lintundo PGAIRLOCK_FILES=$'migrations/V6__t.sql\nmigrations/U6__t.sql'
expect "job lint excludes undo files" "lint --json -- migrations/V6__t.sql" "$(grep '^lint' "$jlog")"
runjob option PGAIRLOCK_FILES="--help"
expect "job option-like file name: usage exit-code" 2 "$(cat "$jout/exit-code")"
runjob undoonly PGAIRLOCK_FILES="migrations/U4__idx.sql"
expect "job only undo files: usage exit-code" 2 "$(cat "$jout/exit-code")"

runjob linterr FAKE_LINT=lint-error FAKE_LINT_EXIT=2 PGAIRLOCK_GITLAB_TOKEN=t
expect "job lint usage error: exit-code passes through" 2 "$(cat "$jout/exit-code")"
expect "job lint usage error: no note" 0 "$(wc -l < "$clog" | tr -d ' ')"
runjob lintgarbage FAKE_LINT=../../test/fake-pgairlock FAKE_LINT_EXIT=0
expect "job lint output not an envelope: environment exit-code" 5 "$(cat "$jout/exit-code")"
expect "job lint output not an envelope: no Code Quality report" no "$([[ -e "$jout/gl-code-quality-report.json" ]] && echo yes || echo no)"

# Fail closed on missing or contradictory evidence: no note, and the job fails whatever fail_on says.
for c in "noproof:FAKE_VERDICT=none FAKE_EXIT=0" "garbage:FAKE_PROOF=garbage FAKE_EXIT=0" "contradiction:FAKE_VERDICT=red FAKE_EXIT=0" "env:FAKE_VERDICT=none FAKE_EXIT=5"; do
  name="${c%%:*}"; vars="${c#*:}"
  # shellcheck disable=SC2086 # vars is a list of NAME=value words on purpose
  runjob "bad-$name" $vars PGAIRLOCK_FAIL_ON=never PGAIRLOCK_GITLAB_TOKEN=t
  expect "job $name: fails even with fail_on never" 1 "$jrc"
  expect "job $name: environment exit-code" 5 "$(cat "$jout/exit-code")"
  expect "job $name: no note posted" 0 "$(grep -c -E '^(POST|PUT)' "$clog")"
done
runjob tplcmd FAKE_VERDICT=green PGAIRLOCK_TEMPLATE_COMMAND='echo "built $PGAIRLOCK_TEMPLATE" > "$CI_PROJECT_DIR/../tpl.txt"' PGAIRLOCK_TEMPLATE=myapp_tpl
expect "job template_command: runs before the rehearsal" "built myapp_tpl" "$(cat "$tmp/tpl.txt" 2> /dev/null)"
runjob tplfail PGAIRLOCK_TEMPLATE_COMMAND='false'
expect "job template_command failure: environment exit-code" 5 "$(cat "$jout/exit-code")"
expect "job template_command failure: nothing rehearsed" 0 "$(grep -c '^rehearse' "$jlog")"
runjob labfail FAKE_LAB_EXIT=1
expect "job lab init failure: environment exit-code" 5 "$(cat "$jout/exit-code")"

runjob notefail FAKE_VERDICT=green PGAIRLOCK_GITLAB_TOKEN=t FAKE_CURL_FAIL=write
expect "job green but the note could not be written: fails" 1 "$jrc"
runjob nonote FAKE_VERDICT=green PGAIRLOCK_GITLAB_TOKEN=t PGAIRLOCK_NOTE=false
expect "job note false: no API call" "0 0" "$jrc $(wc -l < "$clog" | tr -d ' ')"

runjob from PGAIRLOCK_FROM=flyway PGAIRLOCK_DIR=db/migration PGAIRLOCK_TOOL_VERSION=10.0.0 FAKE_LINT=lint-findings FAKE_LINT_EXIT=1
expect "job from/dir: lint reads the tool directory" "lint --json --from flyway --dir db/migration --pending all --tool-version 10.0.0" "$(grep '^lint' "$jlog")"
expect "job from/dir: one rehearsal of the directory" 1 "$(grep -c -F -- 'rehearse --json --from flyway --dir db/migration --pending all --tool-version 10.0.0' "$jlog")"
expect "job from/dir: tool-level finding points at the directory" db/migration "$(jq -r '.[3].location.path' "$jout/gl-code-quality-report.json")"
runjob fromnodir PGAIRLOCK_FROM=flyway
expect "job from without dir: usage exit-code" 2 "$(cat "$jout/exit-code")"

echo
if (( fails > 0 )); then echo "$fails failure(s)"; exit 1; fi
echo "all gitlab tests passed"
