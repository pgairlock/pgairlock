#!/usr/bin/env bash
# The pgairlock GitLab job: lab -> changed migrations -> lint (Code Quality report) ->
# rehearse -> render the proof -> merge request note -> decide (same policy as the GitHub Action).
# Publishes before it decides: the report, proofs and note exist before a red job fails.
#
# Inputs (env, set by templates/pgairlock.yml from the component inputs):
#   PGAIRLOCK_VERSION | PGAIRLOCK_BINARY_PATH   release tag (verified download) or local binary
#   PGAIRLOCK_FILES                             changed migration files (whitespace separated)
#   PGAIRLOCK_MIGRATIONS                        glob of migration files diffed against the MR base
#   PGAIRLOCK_FROM, PGAIRLOCK_DIR               a migration tool's directory instead of files
#   PGAIRLOCK_PENDING, PGAIRLOCK_TOOL_VERSION   with PGAIRLOCK_FROM
#   PGAIRLOCK_BUDGET, PGAIRLOCK_PG_VERSION      rehearsal stall budget (ms), Postgres major
#   PGAIRLOCK_TEMPLATE, PGAIRLOCK_TEMPLATE_COMMAND, PGAIRLOCK_LAB_ROWS
#   PGAIRLOCK_FAIL_ON (red|amber|never), PGAIRLOCK_NOTE (true|false), PGAIRLOCK_OUT_DIR
#   PGAIRLOCK_LAB: job (default: start Postgres in this container on 127.0.0.1) or external
#                  (PGAIRLOCK_LAB_DSN and PGAIRLOCK_LAB_PORT already point at a loopback lab)
#   CI_MERGE_REQUEST_DIFF_BASE_SHA, CI_PROJECT_DIR, CI_JOB_URL and the note variables (note.sh)
set -uo pipefail

here="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
out="${PGAIRLOCK_OUT_DIR:-${CI_PROJECT_DIR:-$PWD}/pgairlock}"
say() { echo "pgairlock: $*"; }
err() { echo "pgairlock: ERROR $*" >&2; }

# A fresh output directory: only what this job produced is published.
if ! rm -rf "$out" || ! mkdir -p "$out"; then
  err "cannot create the output directory $out"
  exit 1
fi
work="$(mktemp -d)"
export PGAIRLOCK_WORK_DIR="$work"
# The lab config holds the lab role passwords: keep it out of the artifacts.
export PGAIRLOCK_LAB_CONFIG="$work/lab.json"

case "${PGAIRLOCK_FAIL_ON:-red}" in red | amber | never) ;; *)
  err "fail_on must be red, amber or never (got '${PGAIRLOCK_FAIL_ON:-}')"
  exit 1 ;;
esac

# exit code ranking: usage/policy/environment errors > red > amber > green
rank() { case "$1" in 0) echo 0 ;; 3) echo 1 ;; 1) echo 2 ;; *) echo 3 ;; esac; }
code=0
worst() { if (($(rank "$1") > $(rank "$code"))); then code="$1"; fi; }

# Prints the verdict of a structurally valid pgairlock.proof/v1 document, or nothing
# (same check as action/scripts/run.sh).
proof_verdict() {
  local n v
  n="$(jq -s length "$1" 2> /dev/null)" || return 0
  [[ "$n" == 1 ]] || return 0
  v="$(jq -r '
    def sha: type == "string" and test("^sha256:[0-9a-f]{64}$");
    select(type == "object"
      and .schema == "pgairlock.proof/v1"
      and (.proof_digest | sha) and (.manifest_sha | sha)
      and (.label | type == "string") and (.change | type == "object")
      and all(.trials, .observations, .invariants, .attacks, .warnings, .not_checked, .ai_notes, .runs; type == "array")
      and (.verdict == "red" or .verdict == "amber" or .verdict == "green"))
    | .verdict' "$1" 2> /dev/null)" || return 0
  printf '%s' "$v"
}
want_verdict() { case "$1" in 0) echo green ;; 1) echo red ;; 3) echo amber ;; esac; }

# Changed migration files: PGAIRLOCK_FILES, or the files matching PGAIRLOCK_MIGRATIONS that the
# merge request adds or modifies (diff against CI_MERGE_REQUEST_DIFF_BASE_SHA).
select_files() {
  files=()
  if [[ -n "${PGAIRLOCK_FILES:-}" ]]; then
    # Split on whitespace only; no glob expansion of user input.
    read -r -a files <<< "$(printf '%s' "$PGAIRLOCK_FILES" | tr '\n\t' '  ')"
    return 0
  fi
  local base="${CI_MERGE_REQUEST_DIFF_BASE_SHA:-}" pattern="${PGAIRLOCK_MIGRATIONS:-migrations/**/*.sql}"
  if [[ ! "$base" =~ ^[0-9a-f]{40}([0-9a-f]{24})?$ ]]; then
    err "no merge request diff base (CI_MERGE_REQUEST_DIFF_BASE_SHA); run in a merge request pipeline or set the files input"
    return 1
  fi
  if ! git cat-file -e "$base^{commit}" 2> /dev/null; then
    git fetch --quiet --no-tags --depth=1 origin "$base" || { err "cannot fetch the merge request base $base"; return 1; }
  fi
  local list
  list="$(git -c core.quotePath=false diff --name-only --diff-filter=AM --no-renames "$base" HEAD -- ":(glob)$pattern")" ||
    { err "git diff against $base failed"; return 1; }
  while IFS= read -r f; do [[ -n "$f" ]] && files+=("$f"); done <<< "$list"
  return 0
}

analyze() {
  local common=()
  [[ -n "${PGAIRLOCK_PG_VERSION:-}" ]] && common+=(--pg-version "$PGAIRLOCK_PG_VERSION")
  [[ -n "${PGAIRLOCK_BUDGET:-}" ]] && common+=(--budget "$PGAIRLOCK_BUDGET")

  # What to check (before the lab starts: a usage error fails fast): a tool's migrations directory, or changed files.
  local src=() fallback
  files=()
  if [[ -n "${PGAIRLOCK_FROM:-}" ]]; then
    local d="${PGAIRLOCK_DIR:-}"
    if [[ -z "$d" || "$d" == -* || "$PGAIRLOCK_FROM" == -* ]]; then
      err "from needs dir (a migrations directory not starting with '-')"; code=2; return
    fi
    src=(--from "$PGAIRLOCK_FROM" --dir "$d" --pending "${PGAIRLOCK_PENDING:-all}")
    [[ -n "${PGAIRLOCK_TOOL_VERSION:-}" ]] && src+=(--tool-version "$PGAIRLOCK_TOOL_VERSION")
    fallback="$d"
  else
    select_files || { code=2; return; }
    local f
    for f in ${files[@]+"${files[@]}"}; do
      if [[ "$f" == -* ]]; then err "file name '$f' starts with '-'"; code=2; return; fi
    done
    # An empty selection proves nothing: a usage error, never success.
    if ((${#files[@]} == 0)); then
      err "no migration files selected (no added or modified file matches the migrations input); nothing was proven"
      code=2; return
    fi
    fallback="${files[0]}"
  fi

  local bin
  bin="$(bash "$here/resolve-binary.sh")" || { code=5; return; }

  if [[ "${PGAIRLOCK_LAB:-job}" == job ]]; then
    export PGAIRLOCK_LAB_PORT="${PGAIRLOCK_LAB_PORT:-5432}"
    PGAIRLOCK_LAB_PASSWORD="$(od -An -N16 -tx1 /dev/urandom | tr -d ' \n')"
    export PGAIRLOCK_LAB_PASSWORD
    bash "$here/lab.sh" || { err "the lab Postgres did not start"; code=5; return; }
    export PGAIRLOCK_LAB_DSN="postgres://postgres:${PGAIRLOCK_LAB_PASSWORD}@127.0.0.1:${PGAIRLOCK_LAB_PORT}/postgres?sslmode=disable"
  fi

  local rows="${PGAIRLOCK_LAB_ROWS:-100000}"
  [[ "$rows" =~ ^[1-9][0-9]*$ ]] || { err "lab_rows must be a positive integer"; code=2; return; }
  say "lab init ($rows rows)"
  "$bin" lab init --rows "$rows" --customers "$(((rows + 19) / 20))" > "$out/lab-init.log" 2>&1 ||
    { cat "$out/lab-init.log" >&2; err "pgairlock lab init failed"; code=5; return; }
  if [[ -n "${PGAIRLOCK_TEMPLATE_COMMAND:-}" ]]; then
    say "building the lab template (template_command)"
    # psql without arguments reaches the lab (job lab: the generated password; external: the DSN).
    (
      if [[ -n "${PGAIRLOCK_LAB_PASSWORD:-}" ]]; then
        export PGHOST=127.0.0.1 PGPORT="$PGAIRLOCK_LAB_PORT" PGUSER=postgres PGPASSWORD="$PGAIRLOCK_LAB_PASSWORD" PGDATABASE=postgres
      fi
      exec bash -euo pipefail -c "$PGAIRLOCK_TEMPLATE_COMMAND"
    ) || { err "template_command failed"; code=5; return; }
  fi


  # Lint -> Code Quality report.
  say "lint"
  local rc rc2
  if ((${#src[@]} > 0)); then
    "$bin" lint --json "${src[@]}" > "$out/lint.json"; rc=$?
  else
    # Undo (U…) files are rollbacks, not forward migrations: lint plans each file on its
    # own, so a DROP in an undo file would fail the job (review of #309).
    local lintfiles=() lf
    for lf in "${files[@]}"; do [[ "$(basename "$lf")" == U* ]] || lintfiles+=("$lf"); done
    if ((${#lintfiles[@]} == 0)); then err "only undo (U...) files changed; nothing to rehearse"; code=2; return; fi
    "$bin" lint --json -- "${lintfiles[@]}" > "$out/lint.json"; rc=$?
  fi
  case "$rc" in
    0 | 1)
      if ! bash "$here/codequality.sh" "$out/lint.json" "$fallback" "${PGAIRLOCK_FROM:-}" > "$out/gl-code-quality-report.json"; then
        rm -f "$out/gl-code-quality-report.json"
        err "the lint output is not a valid lint envelope"; code=5; return
      fi
      worst "$rc" ;;
    *) err "pgairlock lint exited $rc"; cat "$out/lint.json" >&2; code="$rc"; return ;;
  esac

  # Rehearse: once for a tool's directory (the pending migrations in order), or once per
  # changed forward file, each on a fresh clone of the template (U... files are undo files).
  : > "$out/proofs.tsv"
  local i=0 label
  local jobs=()
  if ((${#src[@]} > 0)); then
    jobs=("$PGAIRLOCK_DIR")
  else
    for f in "${files[@]}"; do [[ "$(basename "$f")" == U* ]] || jobs+=("$f"); done
    if ((${#jobs[@]} == 0)); then err "only undo (U...) files changed; nothing to rehearse"; code=2; return; fi
  fi
  for label in "${jobs[@]}"; do
    i=$((i + 1))
    local proof="$out/proof-$i.json" args=()
    if ((${#src[@]} > 0)); then
      args=("${src[@]}")
    else
      args=(--file "$label")
      # The undo file is the sibling U… file in the forward file's own directory (review of #309).
      local u want
      want="$(dirname "$label")/U$(basename "$label" | cut -c2-)"
      local found=""
      for u in "${files[@]}"; do
        if [[ "$u" == "$want" || "./$u" == "$want" ]]; then found="$u"; break; fi
      done
      # An undo file the merge request did not change still exists in the checkout (review of #309).
      if [[ -z "$found" && -f "$want" ]]; then found="${want#./}"; fi
      if [[ -n "$found" ]]; then args+=(--undo "$found"); fi
    fi
    say "rehearse $label"
    "$bin" rehearse --json "${args[@]}" ${common[@]+"${common[@]}"} --out "$proof" > "$out/rehearse-$i.json"; rc=$?
    case "$rc" in
      0 | 1 | 3)
        local got=""
        [[ -s "$proof" ]] && got="$(proof_verdict "$proof")"
        if [[ -z "$got" ]]; then
          err "pgairlock rehearse exited $rc but wrote no valid proof for $label"; code=5; return
        elif [[ "$got" != "$(want_verdict "$rc")" ]]; then
          err "pgairlock rehearse exited $rc but the proof for $label says $got; refusing contradictory evidence"; code=5; return
        fi
        # The renderer re-checks the verdict and exits like it (0 green, 1 red, 3 amber).
        "$bin" prove --proof "$proof" --format md > "$out/proof-$i.md" 2> "$out/render-$i.log"; rc2=$?
        if [[ "$(want_verdict "$rc2")" != "$got" || "$(head -n 1 "$out/proof-$i.md")" != "<!-- pgairlock-proof -->" ]]; then
          err "pgairlock prove could not render $proof (exit $rc2)"; code=5; return
        fi
        printf '%s\t%s\n' "$label" "$out/proof-$i.md" >> "$out/proofs.tsv"
        say "$label: $got"
        worst "$rc" ;;
      *) err "pgairlock rehearse exited $rc for $label"; cat "$out/rehearse-$i.json" >&2; code="$rc"; return ;;
    esac
  done
}

note_failed=0
files=()
analyze
echo "$code" > "$out/exit-code"

# Publish the note only with a trustworthy result (every rehearsal rendered).
if [[ "$code" =~ ^[013]$ && -s "$out/proofs.tsv" ]]; then
  if bash "$here/body.sh" "$out/proofs.tsv" "$out/lint.json" > "$out/note.md"; then
    if [[ "${PGAIRLOCK_NOTE:-true}" == true ]]; then
      bash "$here/note.sh" "$out/note.md" || note_failed=1
    fi
  else
    err "cannot build the merge request note"
    code=5
  fi
fi
say "exit code $code"
EXIT_CODE="$code" bash "$here/decide.sh" || exit 1
if ((note_failed)); then
  err "PGAIRLOCK_GITLAB_TOKEN is set but the merge request note could not be written"
  exit 1
fi
exit 0
