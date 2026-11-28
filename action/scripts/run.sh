#!/usr/bin/env bash
# Runs `pgairlock prove` on the selected migration files and records the outcome.
# Never fails because of the verdict: decide.sh does that after artifacts, SARIF
# and the comment are published. Writes to $GITHUB_OUTPUT:
#   exit-code, verdict, out-dir, markdown, sarif
set -uo pipefail

out="${GITHUB_OUTPUT:-/dev/stdout}"
bin="${PGAIRLOCK_BIN:?PGAIRLOCK_BIN is required}"
dir="${OUT_DIR:?OUT_DIR is required}"
if ! mkdir -p "$dir" || [[ ! -d "$dir" || ! -w "$dir" ]]; then
  # Without a writable output directory there is no proof: environment error (5), never a verdict.
  echo "::error::output directory '$dir' is not a writable directory" >&2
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

if [[ ${#files[@]} -eq 0 ]]; then
  echo "::notice::pgairlock: no migration files matched; nothing to prove"
  { echo "exit-code=0"; echo "verdict="; echo "out-dir="; echo "markdown="; echo "sarif="; } >> "$out"
  exit 0
fi

echo "pgairlock: proving ${#files[@]} file(s)"
"$bin" prove --json --out "$dir" --pg-version "${INPUT_PG_VERSION:-17}" -- "${files[@]}" > "$dir/envelope.json"
code=$?

verdict=""
if [[ -s "$dir/proof.json" ]]; then
  verdict="$(jq -r '.verdict // empty' "$dir/proof.json" 2>/dev/null || true)"
  case "$verdict" in red | amber | green) ;; *) verdict="" ;; esac
fi
markdown=""
[[ -s "$dir/proof.md" ]] && markdown="$dir/proof.md"
sarif=""
[[ -s "$dir/pgairlock.sarif" ]] && sarif="$dir/pgairlock.sarif"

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
