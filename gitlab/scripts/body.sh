#!/usr/bin/env bash
# Builds the merge request note: the pgairlock marker on the first line (the same marker as the
# GitHub comment), then each rendered proof, a lint summary and a link to the job.
# Usage: body.sh PROOFS_LIST LINT_ENVELOPE > note.md
#   PROOFS_LIST   lines "<label><TAB><proof.md>", one per rehearsal, in order.
#   LINT_ENVELOPE the `pgairlock lint --json` envelope (may be missing).
# Every proof Markdown must start with the marker (it is rendered by `pgairlock prove`);
# otherwise nothing is printed and the exit code is 1. Labels are repository paths, which a
# merge request author controls: they are reduced to [A-Za-z0-9._/-] and shown as code.
set -euo pipefail

marker="<!-- pgairlock-proof -->"
list="${1:?usage: body.sh PROOFS_LIST LINT_ENVELOPE}"
lint="${2:-}"
max="${PGAIRLOCK_NOTE_MAX_BYTES:-900000}" # GitLab notes hold up to 1,000,000 characters

[[ -s "$list" ]] || { echo "pgairlock: no rendered proof to post" >&2; exit 1; }

out="$(mktemp)"
trap 'rm -f "$out"' EXIT
printf '%s\n' "$marker" > "$out"
n=0
while IFS=$'\t' read -r label md; do
  [[ -n "$md" ]] || continue
  if [[ ! -s "$md" || "$(head -n 1 "$md")" != "$marker" ]]; then
    echo "pgairlock: $md does not start with the pgairlock marker; refusing to post" >&2
    exit 1
  fi
  n=$((n + 1))
  safe="$(printf '%s' "$label" | LC_ALL=C tr -c 'A-Za-z0-9._/-' '_')"
  if (( n > 1 )); then printf '\n---\n\n' >> "$out"; fi
  # shellcheck disable=SC2016 # literal backticks: the label is shown as code
  printf '#### `%s`\n\n' "$safe" >> "$out"
  tail -n +2 "$md" >> "$out"
done < "$list"
(( n > 0 )) || { echo "pgairlock: no rendered proof to post" >&2; exit 1; }

# Lint summary: counts per rule id and severity only (no free text from the migration).
if [[ -n "$lint" && -s "$lint" ]] && jq -e '.ok == true' "$lint" > /dev/null 2>&1; then
  summary="$(jq -r '[.data.findings[] | select((.status // "") != "ignored")
      | select((.rule // "") | test("^[A-Z]+[0-9]+$")) | select((.severity // "") | test("^(error|warning)$"))]
    | group_by(.rule + " " + .severity) | map("- \(.[0].rule) \(.[0].severity): \(length)") | .[]' "$lint")"
  printf '\n**Lint findings** (details in the Code Quality report)\n' >> "$out"
  if [[ -n "$summary" ]]; then printf '%s\n' "$summary" >> "$out"; else printf -- '- None.\n' >> "$out"; fi
fi

if [[ "${CI_JOB_URL:-}" =~ ^https?://[A-Za-z0-9.:/_-]+$ ]]; then
  printf '\n_Artifacts (proof.json, proof.md, Code Quality report): %s_\n' "$CI_JOB_URL" >> "$out"
fi

if (( $(wc -c < "$out") > max )); then
  head -c "$max" "$out"
  printf '\n\n_Truncated: the full proof is in the job artifacts._\n'
else
  cat "$out"
fi
