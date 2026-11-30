#!/usr/bin/env bash
# Maintainer-dispatched golden regeneration (.github/workflows/golden-regen.yml, lesson L3).
# The workflow runs this script from the default branch, never from the PR. Git subcommands act on the current directory.
#   allowed <login> <resolvers>   pass when <login> is in the comma-separated <resolvers> list (the AI_REVIEW_RESOLVERS
#                                 repo variable); an empty list trusts nobody (fail closed)
#   plan <tests>                  <tests> is `all` or a comma-separated list of allowlisted test names; prints
#                                 "<package><TAB><-run regex>" lines, renderer goldens first (the CLI prove test reads them)
#   check                         the index against HEAD may only add or modify regular files (mode 100644) under the
#                                 golden directories below; prints the changed paths
#   report <pr> <tests> <login>   Markdown report of the staged golden changes: per-file line counts, for JSON the keys
#                                 added and removed and the leaf values changed, then the diff (truncated)
#   message <tests> <login> <id>  commit message for the staged golden changes
# Exit codes: 0 pass, 1 refused, 2 usage.
set -uo pipefail
die() { echo "golden-regen: $*" >&2; exit 1; }

# Allowlist: test name -> package. Only these tests take -update; only these directories may change.
tests_table='pkg/proof/render	TestMarkdownGolden
pkg/proof/render	TestSARIFGoldenAndSchema
internal/cli	TestLintJSONGoldenAndExitCodes
internal/cli	TestPlanJSONGolden
internal/cli	TestProveRendersExampleProofsWithVerdictExitCodes
internal/cli	TestDiffJSONGolden'
golden_dirs_re='^(internal/cli/testdata|pkg/proof/render/testdata)/'

staged() { git diff --cached --name-only --no-renames -z; }
# files=() of the staged paths (portable to bash 3.2, which has no mapfile).
load_staged() { files=(); while IFS= read -r -d '' f; do files+=("$f"); done < <(staged); }

case "${1:-}" in
  allowed)
    [[ $# -eq 3 ]] || exit 2
    [[ -n "$2" ]] || die "no actor"
    IFS=',' read -ra list <<<"$3"
    for r in ${list[@]+"${list[@]}"}; do r="${r//[[:space:]]/}"; [[ -n "$r" && "$r" == "$2" ]] && { echo "$2 is a trusted maintainer"; exit 0; }; done
    die "$2 is not in AI_REVIEW_RESOLVERS; only a listed maintainer may regenerate goldens" ;;

  plan)
    [[ $# -eq 2 ]] || exit 2
    sel="${2//[[:space:]]/}"; [[ -n "$sel" ]] || die "no tests selected"
    if [[ "$sel" == all ]]; then want="$(cut -f2 <<<"$tests_table" | paste -sd, -)"; else want="$sel"; fi
    IFS=',' read -ra names <<<"$want"
    for n in "${names[@]}"; do [[ -n "$n" ]] && { cut -f2 <<<"$tests_table" | grep -qxF -- "$n" || die "unknown golden test '$n' (allowed: all, $(cut -f2 <<<"$tests_table" | paste -sd, - | sed 's/,/, /g'))"; }; done
    for pkg in pkg/proof/render internal/cli; do
      re=""
      while IFS=$'\t' read -r p t; do
        [[ "$p" == "$pkg" ]] || continue
        for n in "${names[@]}"; do [[ "$n" == "$t" ]] && { re="${re:+$re|}$t"; break; }; done
      done <<<"$tests_table"
      [[ -n "$re" ]] && printf './%s\t^(%s)$\n' "$pkg" "$re"
    done
    exit 0 ;;

  check)
    [[ $# -eq 1 ]] || exit 2
    bad=0; n=0
    while IFS= read -r -d '' meta && IFS= read -r -d '' path; do
      read -r _ newmode _ _ status <<<"${meta#:}"
      n=$((n + 1))
      if [[ ! "$path" =~ $golden_dirs_re ]]; then echo "refused: $path is outside the golden directories" >&2; bad=1
      elif [[ "$status" != A && "$status" != M ]]; then echo "refused: $path has status $status (only added or modified goldens)" >&2; bad=1
      elif [[ "$newmode" != 100644 ]]; then echo "refused: $path has mode $newmode (only regular files)" >&2; bad=1
      else echo "$path"; fi
    done < <(git diff --cached --raw --no-renames -z)
    [[ $bad -eq 0 ]] || die "the regeneration changed files it may not change; nothing is committed"
    [[ $n -gt 0 ]] || echo "no golden changed" >&2
    exit 0 ;;

  report)
    [[ $# -eq 4 ]] || exit 2
    pr="$2"; tests="$3"; who="$4"; tmp="$(mktemp -d)"; trap 'rm -rf "$tmp"' EXIT
    keys='[paths | map(if type == "number" then "[]" else tostring end) | join(".")] | unique | .[]'
    leaves='[paths(scalars) as $p | {key: ($p | map(tostring) | join(".")), value: getpath($p)}] | from_entries'
    load_staged
    echo "### Golden regeneration for #$pr"
    echo
    echo "Dispatched by @$who; tests: \`$tests\`; regenerated on PR head \`$(git rev-parse --short HEAD)\`."
    echo
    if [[ ${#files[@]} -eq 0 ]]; then echo "No golden file changed: the goldens already match the output."; exit 0; fi
    echo "| File | Lines | Semantic change |"
    echo "|---|---|---|"
    : > "$tmp/added"
    for f in "${files[@]}"; do
      read -r plus minus _ < <(git diff --cached --numstat -- "$f")
      sem="text"
      if [[ "$f" == *.json ]]; then
        git show "HEAD:$f" > "$tmp/old" 2>/dev/null || echo 'null' > "$tmp/old"
        git show ":$f" > "$tmp/new"
        if jq . "$tmp/old" >/dev/null 2>&1 && jq . "$tmp/new" >/dev/null 2>&1; then
          jq -r "$keys" "$tmp/old" | sort -u > "$tmp/ko"; jq -r "$keys" "$tmp/new" | sort -u > "$tmp/kn"
          comm -13 "$tmp/ko" "$tmp/kn" > "$tmp/ka"; comm -23 "$tmp/ko" "$tmp/kn" > "$tmp/kr"
          changed="$(jq -n --slurpfile a "$tmp/old" --slurpfile b "$tmp/new" "(\$a[0] | $leaves) as \$o | (\$b[0] | $leaves) as \$n
            | [\$n | to_entries[] | .key as \$k | select(\$o | has(\$k)) | select(\$o[\$k] != .value)] | length")"
          sed 's/.*\.//' "$tmp/ka" >> "$tmp/added"
          fmt() { local n; n="$(wc -l < "$1" | tr -d ' ')"; [[ $n -eq 0 ]] && { echo none; return; }
            head -5 "$1" | tr '`|' "'/" | sed 's/.*/`&`/' | paste -sd, - | sed 's/,/, /g'; [[ $n -gt 5 ]] && echo " … ($n)"; }
          sem="keys added: $(fmt "$tmp/ka" | tr -d '\n'); keys removed: $(fmt "$tmp/kr" | tr -d '\n'); leaf values changed: $changed"
          [[ -s "$tmp/kr" || "$changed" != 0 ]] && echo x >> "$tmp/other"
        else sem="not valid JSON"; echo x >> "$tmp/other"; fi
      else echo x >> "$tmp/other"; fi
      echo "| \`$f\` | +$plus −$minus | $sem |"
    done
    names="$(sort -u "$tmp/added" | tr '`|' "'/" | sed 's/.*/`&`/' | paste -sd, - | sed 's/,/, /g')"
    if [[ ! -s "$tmp/other" && -n "$names" ]]; then echo; echo "**Summary:** only $names fields added; no key removed, no value changed."; fi
    echo
    git diff --cached -- "${files[@]}" > "$tmp/diff"
    limit=45000; size="$(wc -c < "$tmp/diff" | tr -d ' ')"
    run="$(grep -o '~*' "$tmp/diff" | awk '{ if (length > m) m = length } END { print m + 0 }')"
    fence="$(printf '%*s' "$(( run < 3 ? 3 : run + 1 ))" '' | tr ' ' '~')"
    echo "<details><summary>Diff ($size bytes$([[ $size -gt $limit ]] && echo ", truncated to $limit"))</summary>"
    echo; echo "${fence}diff"; head -c "$limit" "$tmp/diff"; echo; echo "$fence"; echo; echo "</details>"
    exit 0 ;;

  message)
    [[ $# -eq 4 ]] || exit 2
    load_staged
    [[ ${#files[@]} -gt 0 ]] || die "nothing staged"
    if [[ ${#files[@]} -le 3 ]]; then what="$(for f in "${files[@]}"; do basename "$f"; done | paste -sd, - | sed 's/,/, /g')"
    else what="${#files[@]} golden files"; fi
    printf 'test: regenerate %s (maintainer-dispatched)\n\n' "$what"
    printf 'go test -update for: %s\n\n' "$2"
    printf '%s\n' "${files[@]}"
    printf '\nDispatched-by: %s <%s+%s@users.noreply.github.com>\n' "$3" "$4" "$3"
    exit 0 ;;

  *) exit 2 ;;
esac
