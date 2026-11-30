#!/usr/bin/env bash
# Keeps AGENTS.md and .ai/lessons.md small and well-formed, and the router paths real.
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
# Lessons: .ai/lessons.md exists, stays small, and every entry above the inbox has the four fields in order.
check_lessons() {
  local lf="$1" lsize
  [[ -f "$lf" && -r "$lf" ]] || { echo "missing lessons file: $lf"; return 1; }
  lsize=$(wc -c < "$lf" | tr -d ' ')
  (( lsize <= lessons_max )) || { echo "lessons file is $lsize bytes (limit $lessons_max)"; return 1; }
  awk '
    /^## Inbox/ { inbox=1; next }
    inbox { next }
    /^## / {
      if (n && f != 4) { printf "lessons entry \"%s\" has %d of 4 fields\n", h, f; bad=1 }
      h=$0; n++; f=0
      if ($0 !~ /^## L[0-9]+: [^ ]/) { printf "lessons heading must be \"## L<n>: <title>\": %s\n", $0; bad=1 }
      next
    }
    n && /^- \*\*/ {
      split("Context Problem Rule Applies to", want, " ")
      w = (f < 3) ? want[f+1] : "Applies to"
      if (index($0, "- **" w ":** ") != 1) { printf "lessons entry \"%s\": expected field %s, got: %s\n", h, w, substr($0, 1, 40); bad=1 }
      f++
      if (f == 4 && $0 !~ /`[^`]+`/) { printf "lessons entry \"%s\": Applies to needs backticked paths\n", h; bad=1 }
      next
    }
    END {
      if (n && f != 4) { printf "lessons entry \"%s\" has %d of 4 fields\n", h, f; bad=1 }
      if (!n) { print "lessons file has no entries"; bad=1 }
      if (!inbox) { print "lessons file has no ## Inbox section"; bad=1 }
      exit bad
    }' "$lf"
}
lessons_max=8192
if check_lessons "$root/.ai/lessons.md"; then echo "ok   lessons format and size"; else fail=1; fi
# The check itself must refuse a malformed entry, an oversize file and a missing file.
bad_lessons="$(mktemp)"
printf '# Lessons\n\n## L1: x\n- **Context:** a\n- **Rule:** b\n- **Applies to:** `pkg/`\n\n## Inbox\n' > "$bad_lessons"
if check_lessons "$bad_lessons" >/dev/null; then echo "FAIL lessons check accepted an entry without Problem"; fail=1; else echo "ok   lessons check refuses a malformed entry"; fi
{ printf '# Lessons\n\n## L1: x\n- **Context:** a\n- **Problem:** a\n- **Rule:** b\n- **Applies to:** `pkg/`\n\n## Inbox\n'; head -c 9000 /dev/zero | tr '\0' 'x'; } > "$bad_lessons"
if check_lessons "$bad_lessons" >/dev/null; then echo "FAIL lessons check accepted an oversize file"; fail=1; else echo "ok   lessons check refuses an oversize file"; fi
if check_lessons "$bad_lessons.missing" >/dev/null; then echo "FAIL lessons check accepted a missing file"; fail=1; else echo "ok   lessons check refuses a missing file"; fi
rm -f "$bad_lessons"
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
