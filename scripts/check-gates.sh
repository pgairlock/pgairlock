#!/usr/bin/env bash
# Independent CI gate for the protected gate files (#67). It does not trust the local agent hook.
#   check-gates.sh <base-sha> <head-sha> [<pr> <repo>]
# Fails when the diff base...head (from the merge base) modifies, deletes, changes the type or mode of, or renames
# away any protected gate path that exists at the merge base: lab/regression/**, and under pkg/engine/attack/**
# invariant*, bad.sql, good.sql, doc.md, decide.go and testdata/**; under pkg/engine/lint/rules/** bad.sql and
# good.sql. Additions pass. A maintainer may accept the change with the label gate-change: it counts only when its
# latest labeled/unlabeled event on <pr> is "labeled" by a login in $RESOLVERS (comma-separated, the
# AI_REVIEW_RESOLVERS repo variable; empty trusts nobody). Reads the events with `gh api`.
# Exit codes: 0 pass, 1 fail (including any Git or API error), 2 usage.
set -uo pipefail
label='gate-change'
[[ $# -eq 2 || $# -eq 4 ]] || { echo "usage: check-gates.sh <base-sha> <head-sha> [<pr> <repo>]" >&2; exit 2; }
base="$1" head="$2" pr="${3:-}" repo="${4:-}"
die() { echo "check-gates: $*"; exit 1; }
# Keep this pattern in sync with .claude/hooks/guard.sh (matched case-insensitively there and here).
protected='^(lab/regression/.*|pkg/engine/attack/([^/]+/)*(invariant[^/]*|bad\.sql|good\.sql|doc\.md|decide\.go|testdata/.*)|pkg/engine/lint/rules/([^/]+/)*(bad\.sql|good\.sql))$'

git rev-parse --verify -q "$base^{commit}" >/dev/null || die "base $base is not a commit in this checkout"
git rev-parse --verify -q "$head^{commit}" >/dev/null || die "head $head is not a commit in this checkout"
diff="$(git -c core.quotepath=false diff --no-renames --no-ext-diff --no-textconv --name-status -z "$base...$head" | tr '\0' '\n')" \
  || die "git diff $base...$head failed"
# With -z, name-status prints the status and the path as separate NUL-terminated fields.
changed=()
while IFS= read -r status && IFS= read -r path; do
  [[ "$status" == A ]] && continue
  if grep -Eiq "$protected" <<<"$path"; then changed+=("$status $path"); fi
done <<<"$diff"

if (( ${#changed[@]} == 0 )); then echo "check-gates: ok, no existing gate file changed"; exit 0; fi
echo "check-gates: the PR changes existing gate files (agents may add new ones, never change existing ones):"
printf '  %s\n' "${changed[@]}"
[[ -n "$pr" && -n "$repo" ]] || die "no PR given, so no maintainer label can accept the change"
events="$(gh api --paginate "repos/$repo/issues/$pr/events?per_page=100")" || die "could not read the PR's label events"
verdict="$(jq -rs --arg l "$label" --arg who "${RESOLVERS:-}" '
  ($who | split(",") | map(gsub("^\\s+|\\s+$"; "")) | map(select(. != ""))) as $ok
  | [add // [] | .[] | select((.event | IN("labeled", "unlabeled")) and .label.name? == $l)]
    | sort_by(.created_at // "", .id // 0) | last as $e
  | if $e == null or $e.event != "labeled" then "label \($l) is not set"
    elif ($ok | index($e.actor.login? // "")) == null then "label \($l) was set by \($e.actor.login? // "unknown"), who is not in AI_REVIEW_RESOLVERS"
    else "ok \($e.actor.login)" end' <<<"$events")" || die "the PR's label events are malformed"
if [[ "$verdict" == ok\ * ]]; then echo "check-gates: accepted by ${verdict#ok } with the label $label"; exit 0; fi
die "$verdict; a maintainer in AI_REVIEW_RESOLVERS may accept the change with the label $label"
