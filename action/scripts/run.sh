#!/usr/bin/env bash
# Runs `pgairlock prove` on the selected migration files and records the outcome.
# Never fails because of the verdict: decide.sh does that after artifacts, SARIF
# and the comment are published. Writes to $GITHUB_OUTPUT:
#   exit-code, verdict, out-dir, markdown, sarif
set -uo pipefail

out="${GITHUB_OUTPUT:-/dev/stdout}"
bin="${PGAIRLOCK_BIN:?PGAIRLOCK_BIN is required}"
base="${OUT_DIR:?OUT_DIR is required}"
# A fresh directory per invocation: only artifacts this run produced are ever published,
# never a proof left by an earlier run in the same job.
if ! mkdir -p "$base" || ! dir="$(mktemp -d "$base/run.XXXXXXXX")"; then
  echo "::error::cannot create a fresh output directory under $base" >&2
  { echo "exit-code=5"; echo "verdict="; echo "out-dir="; echo "markdown="; echo "sarif="; } >> "$out"
  exit 0
fi

files=()
if [[ -n "${INPUT_FILES:-}" ]]; then
  # Split on whitespace only; no glob expansion of user input.
  read -r -a files <<< "$(printf '%s' "$INPUT_FILES" | tr '\n\t' '  ')"
else
  if (( BASH_VERSINFO[0] < 4 )); then
    echo "::error::pattern needs bash 4 or newer (globstar); use a Linux runner or the files input" >&2
    { echo "exit-code=2"; echo "verdict="; echo "out-dir="; echo "markdown="; echo "sarif="; } >> "$out"
    exit 0
  fi
  shopt -s globstar nullglob
  # shellcheck disable=SC2206 # the pattern is expanded on purpose
  files=($INPUT_PATTERN)
  shopt -u globstar nullglob
fi

for f in ${files[@]+"${files[@]}"}; do
  if [[ "$f" == -* ]]; then
    echo "::error::file name '$f' starts with '-'" >&2
    { echo "exit-code=2"; echo "verdict="; echo "out-dir=$dir"; echo "markdown="; echo "sarif="; } >> "$out"
    exit 0
  fi
done

# An empty selection proves nothing: a usage error (2), never success. Run the
# action only when migrations changed (for example with a paths filter).
if [[ ${#files[@]} -eq 0 ]]; then
  echo "::error::pgairlock: no migration files selected (files is empty or the pattern matched nothing); nothing was proven" >&2
  { echo "exit-code=2"; echo "verdict="; echo "out-dir="; echo "markdown="; echo "sarif="; } >> "$out"
  exit 0
fi

echo "pgairlock: proving ${#files[@]} file(s)"
"$bin" prove --json --out "$dir" --pg-version "${INPUT_PG_VERSION:-17}" -- "${files[@]}" > "$dir/envelope.json"
code=$?

# A verdict exit code (0 green, 1 red, 3 amber) is trusted only with a proof that has the
# shape of pgairlock.proof/v1 and the same verdict. Missing, empty, malformed or contradictory
# evidence fails closed as an environment error (5): no verdict, no Markdown, no SARIF, so no
# comment and no success are published. Other codes (2, 4, 5) pass through unchanged.
proof_verdict() { # prints the verdict of a structurally valid proof, or nothing
  # Exactly one JSON document: trailing garbage or a second document is not a proof.
  local n v
  n="$(jq -s length "$1" 2>/dev/null)" || return 0
  [[ "$n" == 1 ]] || return 0
  v="$(jq -r '
    def sha: type == "string" and test("^sha256:[0-9a-f]{64}$");
    select(type == "object"
      and .schema == "pgairlock.proof/v1"
      and (.proof_digest | sha) and (.manifest_sha | sha)
      and (.label | type == "string") and (.change | type == "object")
      and all(.trials, .observations, .invariants, .attacks, .warnings, .not_checked, .ai_notes, .runs; type == "array")
      and (.verdict == "red" or .verdict == "amber" or .verdict == "green"))
    | .verdict' "$1" 2>/dev/null)" || return 0
  printf '%s' "$v"
}

verdict=""
case "$code" in
  0 | 1 | 3)
    want=""
    case "$code" in 0) want=green ;; 1) want=red ;; 3) want=amber ;; esac
    got=""
    [[ -s "$dir/proof.json" ]] && got="$(proof_verdict "$dir/proof.json")"
    if [[ -z "$got" ]]; then
      echo "::error::pgairlock exited $code but wrote no valid proof ($dir/proof.json missing, empty or not a pgairlock.proof/v1 document)" >&2
      code=5
    elif [[ "$got" != "$want" ]]; then
      echo "::error::pgairlock exited $code but the proof says $got; refusing contradictory evidence" >&2
      code=5
    else
      verdict="$got"
    fi
    ;;
esac
markdown=""
sarif=""
if [[ -n "$verdict" ]]; then
  [[ -s "$dir/proof.md" ]] && markdown="$dir/proof.md"
  [[ -s "$dir/pgairlock.sarif" ]] && sarif="$dir/pgairlock.sarif"
fi

{
  echo "exit-code=$code"
  echo "verdict=$verdict"
  echo "out-dir=$dir"
  echo "markdown=$markdown"
  echo "sarif=$sarif"
} >> "$out"

if [[ -n "${GITHUB_STEP_SUMMARY:-}" && -n "$markdown" ]]; then
  cat "$markdown" >> "$GITHUB_STEP_SUMMARY"
fi
echo "pgairlock: exit code $code, verdict ${verdict:-none}"
exit 0
