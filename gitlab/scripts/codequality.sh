#!/usr/bin/env bash
# Converts the envelope of `pgairlock lint --json` into a GitLab Code Quality report
# (artifacts:reports:codequality): one JSON array on stdout.
# Usage: codequality.sh LINT_ENVELOPE FALLBACK_PATH [TOOL]
#   FALLBACK_PATH  repository path for findings without a file (with --from, script-level
#                  findings name the tool, TOOL, instead of a file): the migrations directory.
# Severity: error -> critical, warning -> minor. Ignored findings are left out.
# Fingerprint: sha256 of rule, path, migration, message and the occurrence number, not the
# line, so a finding keeps its identity when lines above it move.
# Fails closed (exit 1, nothing on stdout) unless the input is exactly one successful envelope.
set -euo pipefail

in="${1:?usage: codequality.sh LINT_ENVELOPE FALLBACK_PATH [TOOL]}"
fallback="${2:?usage: codequality.sh LINT_ENVELOPE FALLBACK_PATH [TOOL]}"
tool="${3:-}"
project="${CI_PROJECT_DIR:-}"

fail() { echo "pgairlock: $*" >&2; exit 1; }

# Read once: the input may be a pipe.
doc="$(cat "$in" 2> /dev/null)" || fail "lint envelope $in is not readable"
n="$(jq -s length <<< "$doc" 2> /dev/null)" || fail "lint envelope $in is not JSON"
[[ "$n" == 1 ]] || fail "lint envelope $in must hold exactly one JSON document"
jq -e '.ok == true and (.data.findings | type == "array")' <<< "$doc" > /dev/null 2>&1 ||
  fail "lint envelope $in is not a successful lint result"

sha256() { if command -v sha256sum > /dev/null; then sha256sum | cut -d' ' -f1; else shasum -a 256 | cut -d' ' -f1; fi; }

# One compact entry per active finding, with its identity key and occurrence number.
entries="$(jq -c --arg fallback "$fallback" --arg tool "$tool" --arg project "$project" '
  def relpath:
    (if $project != "" and startswith($project + "/") then .[($project | length) + 1:] else . end)
    | sub("^(\\./)+"; "");
  [.data.findings[] | select((.status // "") != "ignored")
    | (.file // "" | relpath) as $p
    | {rule: (.rule // "unknown"), severity: (.severity // ""), message: (.message // ""), fix: (.fix // ""),
       migration: (.migration // ""), line: (.line // 0),
       path: (if $p == "" or ($tool != "" and $p == $tool) then $fallback else $p end)}
    | .key = ([.rule, .path, .migration, .message] | join("\u0000"))] as $fs
  | range(0; $fs | length) as $i
  | $fs[$i] + {n: ([$fs[0:$i][] | select(.key == $fs[$i].key)] | length)}' <<< "$doc")"

items="[]"
while IFS= read -r e; do
  [[ -n "$e" ]] || continue
  fp="$(jq -j '.key, "\u0000", (.n | tostring)' <<< "$e" | sha256)"
  items="$(jq -c --argjson e "$e" --arg fp "$fp" '. + [{
    description: ($e.rule + ": " + $e.message + (if $e.fix != "" then ". Fix: " + $e.fix else "" end)),
    check_name: $e.rule,
    fingerprint: $fp,
    severity: (if $e.severity == "error" then "critical" elif $e.severity == "warning" then "minor" else "info" end),
    location: {path: $e.path, lines: {begin: ([$e.line, 1] | max)}}
  }]' <<< "$items")"
done <<< "$entries"

jq . <<< "$items"
