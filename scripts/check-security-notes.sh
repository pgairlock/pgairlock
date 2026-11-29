#!/usr/bin/env bash
# Keeps the security notes honest: every Go test cited in backticks (`TestName`) must exist
# as `func TestName(` in a *_test.go file, and every cited repository path must exist.
# Usage: scripts/check-security-notes.sh [file ...]   (default: security-notes.md and the site page)
set -uo pipefail
root="$(cd "$(dirname "$0")/.." && pwd)"
if (( $# == 0 )); then
  set -- "$root/security-notes.md" "$root/docs/site/src/content/docs/security.md"
fi
fail=0
cited=0
for f in "$@"; do
  [[ -f "$f" && -r "$f" ]] || { echo "FAIL missing or unreadable notes file: $f"; fail=1; continue; }
  # Extract first and check the status (grep: 1 = no match, >1 = read error), so a failure
  # cannot vanish inside a process substitution.
  toks="$(grep -o '`[^`]*`' -- "$f")"; rc=$?
  if (( rc > 1 )); then echo "FAIL cannot read notes file: $f"; fail=1; continue; fi
  while IFS= read -r tok; do
    [[ -z "$tok" ]] && continue
    if [[ "$tok" =~ ^Test[A-Za-z0-9_]+$ ]]; then
      cited=$((cited + 1))
      if grep -rqE --include='*_test.go' --exclude-dir=.git --exclude-dir=node_modules "^func ${tok}\(" "$root"; then
        echo "ok   test $tok"
      else
        echo "FAIL $f cites $tok, but no func $tok exists"; fail=1
      fi
    elif [[ "$tok" =~ ^(\.github|\.claude|action|cmd|internal|pkg|schema|scripts|web|lab)/[A-Za-z0-9._/-]+$ ]]; then
      if [[ -e "$root/$tok" ]]; then echo "ok   path $tok"; else echo "FAIL $f cites missing path $tok"; fail=1; fi
    fi
  done < <(printf '%s\n' "$toks" | tr -d '`' | sort -u)
done
# A notes file that cites no test at all means the extraction broke, not that all is well.
if (( cited == 0 )); then echo "FAIL no test names cited in $*"; fail=1; fi
exit $fail
