#!/usr/bin/env bash
# Blocks internal references from entering the repository.
# The pattern list is NOT stored in this repository. Sources, in order:
#   1. $PGAIRLOCK_PRIVATE_PATTERNS (newline-separated regexes, e.g. a CI secret)
#   2. $PGAIRLOCK_PRIVATE_PATTERNS_FILE
#   3. ~/.config/pgairlock/private-patterns.txt
# Modes:
#   check-private.sh                 scan tracked + staged files (default)
#   check-private.sh --stdin         scan text from stdin (used by agent hooks)
#   check-private.sh --commits RANGE scan commit messages in RANGE
# Exit: 0 clean, 1 match found, 3 no pattern source (fail closed unless PGAIRLOCK_PRIVATE_OPTIONAL=1)
set -uo pipefail

load_patterns() {
  if [[ -n "${PGAIRLOCK_PRIVATE_PATTERNS:-}" ]]; then printf '%s\n' "$PGAIRLOCK_PRIVATE_PATTERNS"; return 0; fi
  local f="${PGAIRLOCK_PRIVATE_PATTERNS_FILE:-$HOME/.config/pgairlock/private-patterns.txt}"
  if [[ -r "$f" ]]; then cat "$f"; return 0; fi
  return 1
}

patterns_file="$(mktemp)"; trap 'rm -f "$patterns_file"' EXIT
if ! load_patterns | grep -v '^[[:space:]]*#' | grep -v '^[[:space:]]*$' > "$patterns_file" || [[ ! -s "$patterns_file" ]]; then
  if [[ "${PGAIRLOCK_PRIVATE_OPTIONAL:-0}" == "1" ]]; then echo "private-check: no pattern source, skipped (optional mode)" >&2; exit 0; fi
  echo "private-check: no pattern source configured; failing closed" >&2; exit 3
fi

mode="${1:-files}"
case "$mode" in
  --stdin)
    if grep -E -i -q -f "$patterns_file"; then echo "private-check: blocked, content contains a denylisted internal reference" >&2; exit 1; fi
    exit 0 ;;
  --commits)
    range="${2:?range required}"
    if git log --format='%B' "$range" | grep -E -i -q -f "$patterns_file"; then echo "private-check: a commit message in $range contains a denylisted internal reference" >&2; exit 1; fi
    exit 0 ;;
  *)
    found=0
    while IFS= read -r -d '' f; do
      [[ -f "$f" ]] || continue
      if printf '%s\n' "$f" | grep -E -i -q -f "$patterns_file"; then echo "private-check: denylisted reference in file name: $f" >&2; found=1; continue; fi
      if grep -I -E -i -q -f "$patterns_file" -- "$f" 2>/dev/null; then echo "private-check: denylisted reference in: $f" >&2; found=1; fi
    done < <(git ls-files -z --cached --others --exclude-standard)
    exit $found ;;
esac
