#!/usr/bin/env bash
# Runs pgairlock on the selected migrations and records the outcome. Two modes:
#   files/pattern: `pgairlock prove --out DIR -- FILE...` (pgairlock.proof/v1);
#   from/dir:      a migration tool's directory: `pgairlock lint --from --dir`, then
#                  `pgairlock rehearse --from --dir --out`, then `pgairlock prove --proof
#                  --format md|sarif` (pgairlock.proof/v2). On a pull request (BASE_SHA set)
#                  the run is skipped when no file under dir changed.
# Never fails because of the verdict: decide.sh does that after artifacts, SARIF
# and the comment are published. Writes to $GITHUB_OUTPUT:
#   exit-code, verdict, out-dir, markdown, sarif, skipped
set -uo pipefail

out="${GITHUB_OUTPUT:-/dev/stdout}"
bin="${PGAIRLOCK_BIN:?PGAIRLOCK_BIN is required}"
base="${OUT_DIR:?OUT_DIR is required}"

emit() { # exit-code verdict out-dir markdown sarif [skipped]
  {
    echo "exit-code=$1"
    echo "verdict=$2"
    echo "out-dir=$3"
    echo "markdown=$4"
    echo "sarif=$5"
    echo "skipped=${6:-false}"
  } >> "$out"
}
fail() { # exit-code message [out-dir]: an error outcome, no verdict and nothing to publish
  echo "::error::$2" >&2
  emit "$1" "" "${3:-}" "" ""
  exit 0
}

# --- the selection: a migration source (from/dir) or single files ---------------------------
from="${INPUT_FROM:-}"
srcdir="${INPUT_DIR:-}"
tool_version="${INPUT_TOOL_VERSION:-}"
pending="${INPUT_PENDING:-}"
prisma_parse="${INPUT_PRISMA_PARSE:-}"
source_mode=false
if [[ -n "$from" || -n "$srcdir" ]]; then
  source_mode=true
  [[ -n "$from" && -n "$srcdir" ]] || fail 2 "from and dir go together: from names the migration tool (flyway, prisma, drizzle), dir its migrations directory"
  [[ -z "$(printf '%s' "${INPUT_FILES:-}" | tr -d ' \t\n')" ]] || fail 2 "files and from/dir are mutually exclusive: pass single files, or a tool's migrations directory"
  for kv in "from=$from" "dir=$srcdir" "tool-version=$tool_version" "pending=$pending" "prisma-parse=$prisma_parse"; do
    [[ "${kv#*=}" == -* ]] && fail 2 "input ${kv%%=*} '${kv#*=}' starts with '-'"
  done
  [[ -z "$prisma_parse" || "$from" == prisma ]] || fail 2 "prisma-parse needs from: prisma"
  # The directory as the repository names it: code scanning resolves SARIF paths from the root.
  srcdir="${srcdir#"${GITHUB_WORKSPACE:-/nonexistent}"/}"
  while [[ "$srcdir" == ./* ]]; do srcdir="${srcdir#./}"; done
  while [[ "$srcdir" == */ && "$srcdir" != / ]]; do srcdir="${srcdir%/}"; done
  [[ -n "$srcdir" ]] || srcdir=.

  # Changed-migration detection: on a pull request, any changed file under dir (added,
  # modified, deleted or renamed). Nothing changed: nothing to prove, the job skips. A base
  # that cannot be compared fails closed; it is never read as "nothing changed".
  if [[ -n "${BASE_SHA:-}" ]]; then
    # Prisma and Drizzle also read package.json and the lockfiles from dir up to the
    # repository root (version and driver): a change there is a change to prove (review of #312).
    specs=(":(literal)$srcdir")
    case "$from" in
      prisma | drizzle)
        up="$srcdir"
        while :; do
          for meta in package.json package-lock.json pnpm-lock.yaml yarn.lock; do
            if [[ "$up" == . ]]; then specs+=(":(literal)$meta"); else specs+=(":(literal)$up/$meta"); fi
          done
          [[ "$up" == . ]] && break
          if [[ "$up" == */* ]]; then up="${up%/*}"; else up=.; fi
        done
        ;;
    esac
    if ! changed="$(git diff --name-only "$BASE_SHA...HEAD" -- "${specs[@]}" 2>&1)"; then
      fail 5 "cannot list the files changed under $srcdir since the base commit (check out with fetch-depth: 0): $changed"
    fi
    if [[ -z "$changed" ]]; then
      echo "pgairlock: no migration input under $srcdir (or, for $from, its package metadata) changed in this pull request; nothing to prove, skipped"
      emit 0 "" "" "" "" true
      exit 0
    fi
  fi
fi

# A fresh directory per invocation: only artifacts this run produced are ever published,
# never a proof left by an earlier run in the same job.
if ! mkdir -p "$base" || ! dir="$(mktemp -d "$base/run.XXXXXXXX")"; then
  fail 5 "cannot create a fresh output directory under $base"
fi

# The verdict of a structurally valid proof of the expected schema, or nothing.
proof_verdict() { # file schema
  # Exactly one JSON document: trailing garbage or a second document is not a proof.
  local n v
  n="$(jq -s length "$1" 2>/dev/null)" || return 0
  [[ "$n" == 1 ]] || return 0
  v="$(jq -r --arg schema "$2" '
    def sha: type == "string" and test("^sha256:[0-9a-f]{64}$");
    select(type == "object"
      and .schema == $schema
      and (.proof_digest | sha) and (.manifest_sha | sha)
      and (.label | type == "string") and (.change | type == "object")
      and ($schema != "pgairlock.proof/v2" or ((.change.script_sha | sha) and (.change.source | type == "object") and (.change.segments | type == "array")))
      and all(.trials, .observations, .invariants, .attacks, .warnings, .not_checked, .ai_notes, .runs; type == "array")
      and (.verdict == "red" or .verdict == "amber" or .verdict == "green"))
    | .verdict' "$1" 2>/dev/null)" || return 0
  printf '%s' "$v"
}

lint_code=0
if [[ "$source_mode" == true ]]; then
  args=(--from="$from" --dir="$srcdir")
  [[ -n "$tool_version" ]] && args+=(--tool-version="$tool_version")
  [[ -n "$pending" ]] && args+=(--pending="$pending")
  [[ -n "$prisma_parse" ]] && args+=(--prisma-parse="$prisma_parse")
  echo "pgairlock: $from migrations under $srcdir"
  "$bin" lint "${args[@]}" --format sarif > "$dir/lint.sarif"
  lint_code=$?
  case "$lint_code" in
    0 | 1) ;;
    *) fail "$lint_code" "pgairlock lint exited $lint_code; nothing was rehearsed" "$dir" ;;
  esac
  "$bin" rehearse --json "${args[@]}" --pg-version "${INPUT_PG_VERSION:-17}" --out "$dir/proof.json" > "$dir/envelope.json"
  code=$?
  schema=pgairlock.proof/v2
else
  files=()
  if [[ -n "${INPUT_FILES:-}" ]]; then
    # Split on whitespace only; no glob expansion of user input.
    read -r -a files <<< "$(printf '%s' "$INPUT_FILES" | tr '\n\t' '  ')"
  else
    if (( BASH_VERSINFO[0] < 4 )); then
      fail 2 "pattern needs bash 4 or newer (globstar); use a Linux runner or the files input"
    fi
    shopt -s globstar nullglob
    # shellcheck disable=SC2206 # the pattern is expanded on purpose
    files=($INPUT_PATTERN)
    shopt -u globstar nullglob
  fi

  for f in ${files[@]+"${files[@]}"}; do
    [[ "$f" == -* ]] && fail 2 "file name '$f' starts with '-'" "$dir"
  done

  # An empty selection proves nothing: a usage error (2), never success. Run the
  # action only when migrations changed (for example with a paths filter).
  if [[ ${#files[@]} -eq 0 ]]; then
    fail 2 "pgairlock: no migration files selected (files is empty or the pattern matched nothing); nothing was proven"
  fi

  echo "pgairlock: proving ${#files[@]} file(s)"
  "$bin" prove --json --out "$dir" --pg-version "${INPUT_PG_VERSION:-17}" -- "${files[@]}" > "$dir/envelope.json"
  code=$?
  schema=pgairlock.proof/v1
fi

# A verdict exit code (0 green, 1 red, 3 amber) is trusted only with a proof that has the
# shape of the expected schema (v1 for files, v2 for a migration source) and the expected exit.
# In files mode, prove --out lets lint errors override the proof's verdict exit with 1.
# Missing, empty, malformed or contradictory evidence fails closed as an environment error (5):
# no verdict, no Markdown, no SARIF, so no comment and no success are published. Other codes
# (2, 4, 5) pass through unchanged.
verdict=""
case "$code" in
  0 | 1 | 3)
    got=""
    [[ -s "$dir/proof.json" ]] && got="$(proof_verdict "$dir/proof.json" "$schema")"
    want=""
    case "$got" in green) want=0 ;; red) want=1 ;; amber) want=3 ;; esac
    # SARIF contains lint and proof findings; only PGA lint errors override the exit.
    # Ignored lint findings are omitted by the CLI's SARIF renderer.
    if [[ "$source_mode" == false ]] && jq -e -s '
      length == 1 and any(.[0].runs[].results[];
        .level == "error" and (.ruleId | type == "string" and test("^PGA[0-9]+$")))
      ' "$dir/pgairlock.sarif" > /dev/null 2>&1; then
      want=1
    fi
    if [[ -z "$got" ]]; then
      echo "::error::pgairlock exited $code but wrote no valid proof ($dir/proof.json missing, empty or not a $schema document)" >&2
      code=5
    elif [[ "$code" != "$want" ]]; then
      echo "::error::pgairlock exited $code but the proof says $got and the findings imply exit $want; refusing contradictory evidence" >&2
      code=5
    else
      verdict="$got"
    fi
    ;;
esac

# A migration source: render the proof (prove --proof re-checks the verdict), merge the lint
# and proof SARIF into one run with the proof's statement origins under dir, and add the lint
# findings to the comment. Lint errors fail the job as prove --out does (exit 1).
if [[ "$source_mode" == true && -n "$verdict" ]]; then
  rendered=true
  for fmt in md sarif; do
    "$bin" prove --proof "$dir/proof.json" --format "$fmt" > "$dir/render.$fmt"
    rc=$?
    case "$rc" in 0 | 1 | 3) [[ -s "$dir/render.$fmt" ]] || rendered=false ;; *) rendered=false ;; esac
  done
  if [[ "$rendered" == true ]] &&
    jq -e -s 'length == 2 and all(.[]; (.runs | length) == 1)' "$dir/lint.sarif" "$dir/render.sarif" > /dev/null 2>&1 &&
    jq -s --arg d "$srcdir/" '
      .[0].runs[0] as $l | .[1].runs[0] as $p
      | ($p.results | map(.locations |= map(.physicalLocation.artifactLocation.uri |= ($d + .)))) as $pr
      | (($l.tool.driver.rules + $p.tool.driver.rules) | unique_by(.id)) as $rules
      | ($rules | to_entries | map({key: .value.id, value: .key}) | from_entries) as $idx
      | .[1] | .runs[0].tool.driver.rules = $rules
      | .runs[0].results = (($l.results + $pr) | map(.ruleIndex = $idx[.ruleId]))' \
      "$dir/lint.sarif" "$dir/render.sarif" > "$dir/pgairlock.sarif" 2>/dev/null &&
    lint_md="$(jq -r '
      [.runs[0].results[] | ((if (.ruleId | type == "string" and test("^PGA[0-9]+$")) then .ruleId else "other" end)
        + " " + (if (.level | IN("error", "warning", "note")) then .level else "other" end))]
      | group_by(.) | map("- \(.[0]): \(length)") | if length == 0 then "- None." else join("\n") end' "$dir/lint.sarif" 2>/dev/null)"; then
    {
      cat "$dir/render.md"
      # shellcheck disable=SC2016 # literal backticks: Markdown code
      printf '\n**Lint findings** (locations in code scanning and in `lint.sarif` of the workflow artifacts)\n%s\n' "$lint_md"
    } > "$dir/proof.md"
    if [[ "$lint_code" == 1 && "$code" != 1 ]]; then
      code=1
    fi
  else
    echo "::error::pgairlock wrote a $verdict proof but it could not be rendered as Markdown and SARIF" >&2
    rm -f "$dir/proof.md" "$dir/pgairlock.sarif"
    code=5
    verdict=""
  fi
fi

markdown=""
sarif=""
if [[ -n "$verdict" ]]; then
  [[ -s "$dir/proof.md" ]] && markdown="$dir/proof.md"
  [[ -s "$dir/pgairlock.sarif" ]] && sarif="$dir/pgairlock.sarif"
fi

emit "$code" "$verdict" "$dir" "$markdown" "$sarif"

if [[ -n "${GITHUB_STEP_SUMMARY:-}" && -n "$markdown" ]]; then
  cat "$markdown" >> "$GITHUB_STEP_SUMMARY"
fi
echo "pgairlock: exit code $code, verdict ${verdict:-none}"
exit 0
