#!/usr/bin/env bash
# Creates or updates ONE merge request note: the first non-system note written by the token's
# user whose body starts with the pgairlock marker.
# Inputs (env): PGAIRLOCK_GITLAB_TOKEN (project or group access token, scope api, role Reporter
# or higher), CI_API_V4_URL, CI_PROJECT_ID, CI_MERGE_REQUEST_IID. Argument: the note file.
# CI_JOB_TOKEN cannot write notes, so without PGAIRLOCK_GITLAB_TOKEN the note is skipped
# (exit 0); the Code Quality report and the artifacts are still produced.
# Exit 1 when a token is set but the note could not be written.
set -euo pipefail

marker="<!-- pgairlock-proof -->"
file="${1:?usage: note.sh NOTE_FILE}"

if [[ -z "${PGAIRLOCK_GITLAB_TOKEN:-}" ]]; then
  echo "pgairlock: PGAIRLOCK_GITLAB_TOKEN is not set; skipping the merge request note (the proof is in the job artifacts)"
  exit 0
fi
if [[ -z "${CI_MERGE_REQUEST_IID:-}" ]]; then
  echo "pgairlock: not a merge request pipeline; skipping the merge request note"
  exit 0
fi
api="${CI_API_V4_URL:?CI_API_V4_URL is required}"
project="${CI_PROJECT_ID:?CI_PROJECT_ID is required}"
mr="$CI_MERGE_REQUEST_IID"
if [[ ! "$api" =~ ^https?://[A-Za-z0-9.:_-]+(/[A-Za-z0-9._~-]+)*/api/v4$ || ! "$project" =~ ^[0-9]+$ || ! "$mr" =~ ^[0-9]+$ ]]; then
  echo "pgairlock: invalid CI_API_V4_URL, CI_PROJECT_ID or CI_MERGE_REQUEST_IID" >&2
  exit 1
fi
if [[ "$(head -n 1 "$file")" != "$marker" ]]; then
  echo "pgairlock: $file does not start with the pgairlock marker; refusing to post" >&2
  exit 1
fi

# The token goes in a header file, never on the command line.
work="$(mktemp -d)"
trap 'rm -rf "$work"' EXIT
( umask 077; printf 'PRIVATE-TOKEN: %s\n' "$PGAIRLOCK_GITLAB_TOKEN" > "$work/header" )
call() { curl -fsS --retry 3 -H "@$work/header" "$@"; }

me="$(call "$api/user" | jq -r '.id // empty')" || true
if [[ ! "$me" =~ ^[0-9]+$ ]]; then
  echo "pgairlock: PGAIRLOCK_GITLAB_TOKEN cannot read its user (GET /user); check the token and its api scope" >&2
  exit 1
fi

notes="$api/projects/$project/merge_requests/$mr/notes"
existing=""
for ((page = 1; page <= 50; page++)); do
  batch="$(call "$notes?per_page=100&page=$page&sort=asc&order_by=created_at")" || {
    echo "pgairlock: cannot list the merge request notes" >&2
    exit 1
  }
  existing="$(jq -r --argjson me "$me" --arg m "$marker" \
    '[.[] | select(.system != true and .author.id == $me and ((.body // "") | startswith($m)))][0].id // empty' <<< "$batch")"
  [[ -n "$existing" || "$(jq length <<< "$batch")" -lt 100 ]] && break
done

if [[ -n "$existing" ]]; then
  [[ "$existing" =~ ^[0-9]+$ ]] || { echo "pgairlock: unexpected note id" >&2; exit 1; }
  call -X PUT --data-urlencode "body@$file" "$notes/$existing" > /dev/null ||
    { echo "pgairlock: cannot update merge request note $existing" >&2; exit 1; }
  echo "pgairlock: updated merge request note $existing"
else
  call -X POST --data-urlencode "body@$file" "$notes" > /dev/null ||
    { echo "pgairlock: cannot create the merge request note" >&2; exit 1; }
  echo "pgairlock: created merge request note"
fi
