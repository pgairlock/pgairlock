#!/usr/bin/env bash
# Keeps AGENTS.md small and its router paths real.
set -uo pipefail
root="$(cd "$(dirname "$0")/.." && pwd)"
f="$root/AGENTS.md"
max_bytes=12000
size=$(wc -c < "$f" | tr -d ' ')
fail=0
if (( size > max_bytes )); then echo "AGENTS.md is $size bytes (limit $max_bytes)"; fail=1; else echo "ok   AGENTS.md size $size/$max_bytes"; fi
grep -q '^@AGENTS.md' "$root/CLAUDE.md" || { echo "CLAUDE.md must import @AGENTS.md"; fail=1; }
# Every backticked path in the router table must exist (globs are checked by their directory prefix).
while IFS= read -r p; do
  base="${p%%\**}"; base="${base%%\{*}"; base="${base%/}"
  [[ -z "$base" ]] && continue
  if compgen -G "$root/$base*" >/dev/null; then echo "ok   path $p"; else echo "missing router path: $p"; fail=1; fi
done < <(sed -n '/^## Task router/,$p' "$f" | grep -o '`[^`]*`' | tr -d '`' | grep '/')
exit $fail
