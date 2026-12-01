#!/usr/bin/env bash
# Ruleset as code: .github/rulesets/<name>.json holds the branch ruleset as configured in GitHub, normalized.
#   scripts/check-ruleset.sh export <ruleset name> [owner/repo]   print the live ruleset, normalized (to refresh the file)
#   scripts/check-ruleset.sh check [file] [owner/repo]            exit 1 and print a diff when the live ruleset differs
# Normalized: name, target, enforcement, conditions and rules, keys sorted, required checks sorted by context.
# bypass_actors is left out: only admins can read it, and the weekly job's token is not an admin.
set -euo pipefail
norm='{name, target, enforcement, conditions, rules: ([.rules[] | {type, parameters}]
  | map(if .type == "required_status_checks" then .parameters.required_status_checks |= sort_by(.context) else . end))}'

live() { # <name> <repo>
  local id
  id="$(gh api "repos/$2/rulesets" | jq -r --arg n "$1" '.[] | select(.name == $n) | .id' | head -1)"
  [[ -n "$id" ]] || { echo "check-ruleset: no ruleset named '$1' in $2" >&2; return 1; }
  gh api "repos/$2/rulesets/$id" | jq -S "$norm"
}

cmd="${1:-}"; shift || true
case "$cmd" in
  export)
    live "${1:?ruleset name}" "${2:-$(gh repo view --json nameWithOwner --jq .nameWithOwner)}" ;;
  check)
    file="${1:-.github/rulesets/main.json}"
    repo="${2:-$(gh repo view --json nameWithOwner --jq .nameWithOwner)}"
    want="$(jq -S "$norm" "$file")" || { echo "check-ruleset: cannot read $file" >&2; exit 2; }
    got="$(live "$(jq -r .name "$file")" "$repo")" || exit 2
    if [[ "$want" == "$got" ]]; then echo "ruleset '$(jq -r .name "$file")' matches $file"; exit 0; fi
    echo "ruleset '$(jq -r .name "$file")' differs from $file (- file, + live):"
    diff -u --label file --label live <(echo "$want") <(echo "$got") | sed -n "1,60p" || true
    exit 1 ;;
  *) echo "usage: $0 export <name> [repo] | check [file] [repo]" >&2; exit 2 ;;
esac
