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
# Security notes: every cited test must exist; the check itself must reject an unknown test name.
"$root/scripts/check-security-notes.sh" >/dev/null || { "$root/scripts/check-security-notes.sh" | grep -v '^ok'; fail=1; }
tmp="$(mktemp)"; printf 'cites `TestNoSuchTestForTheNotesCheck`\n' > "$tmp"
if "$root/scripts/check-security-notes.sh" "$tmp" >/dev/null; then echo "FAIL check-security-notes.sh accepted an unknown test"; fail=1; else echo "ok   security notes cite existing tests"; fi
# A missing or unreadable notes file fails even when another file cites a valid test.
good="$(mktemp)"; printf 'cites `TestSessionCookie`\n' > "$good"
if "$root/scripts/check-security-notes.sh" "$good" "$tmp.missing" >/dev/null 2>&1; then echo "FAIL check-security-notes.sh accepted a missing file"; fail=1; else echo "ok   security notes check refuses a missing file"; fi
chmod 000 "$tmp"
if [[ -r "$tmp" ]]; then echo "skip unreadable-file case (running as root)"
elif "$root/scripts/check-security-notes.sh" "$good" "$tmp" >/dev/null 2>&1; then echo "FAIL check-security-notes.sh accepted an unreadable file"; fail=1
else echo "ok   security notes check refuses an unreadable file"; fi
rm -f "$tmp" "$good"
exit $fail
