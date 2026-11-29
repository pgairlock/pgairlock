#!/usr/bin/env bash
# Creates or updates ONE pull request comment identified by the hidden marker on its first line.
# Inputs (env): REPO (owner/name), PR_NUMBER, MARKDOWN_FILE, GH_TOKEN (used by gh).
set -euo pipefail

marker="<!-- pgairlock-proof -->"
repo="${REPO:?REPO is required}"
pr="${PR_NUMBER:?PR_NUMBER is required}"
file="${MARKDOWN_FILE:?MARKDOWN_FILE is required}"

if [[ ! "$repo" =~ ^[A-Za-z0-9._-]+/[A-Za-z0-9._-]+$ || ! "$pr" =~ ^[0-9]+$ ]]; then
  echo "::error::invalid repository or pull request number" >&2
  exit 1
fi
if [[ "$(head -n 1 "$file")" != "$marker" ]]; then
  echo "::error::$file does not start with the pgairlock marker; refusing to post" >&2
  exit 1
fi

# GitHub limits comment bodies to 65536 characters.
body="$(mktemp)"
if (( $(wc -c < "$file") > 65000 )); then
  head -c 64000 "$file" > "$body"
  printf '\n\n_Truncated: the full proof is in the workflow artifacts._\n' >> "$body"
else
  cp "$file" "$body"
fi

# The comment we own is the first one whose body starts with the marker and that was written by a bot.
existing="$(gh api --paginate "repos/$repo/issues/$pr/comments" \
  --jq ".[] | select(.user.type == \"Bot\" and (.body | startswith(\"$marker\"))) | .id" | head -n 1)"

if [[ -n "$existing" ]]; then
  gh api -X PATCH "repos/$repo/issues/comments/$existing" -F "body=@$body" > /dev/null
  echo "pgairlock: updated comment $existing"
else
  gh api -X POST "repos/$repo/issues/$pr/comments" -F "body=@$body" > /dev/null
  echo "pgairlock: created comment"
fi
