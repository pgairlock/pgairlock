#!/usr/bin/env bash
# Clean-machine first proof (#237): replays the documented demo exactly as written and times every step.
#
# Where it runs: on the host (a fresh GitHub runner in CI), not in a container. The lab is a Docker container
# bound to 127.0.0.1, as a newcomer runs it; a container around the script would need the Docker socket and
# host networking, which no newcomer has. Instead every documented command runs under `env -i` with a fresh
# HOME (no lab.json, no caches), a PATH of only the installed pgairlock, docker and /usr/bin:/bin (the script
# fails if a Go toolchain is reachable), in a copy of the repository ("from a clone of this repository").
#
# The commands are read from the document (default: the first shell block under "## 60-second demo" in
# README.md), never written here, so the run and the docs cannot drift. Each `# N. ...` comment starts a
# timed step. The run fails when a documented command fails, when the block no longer contains lab init,
# rehearse and prove, or when the total exceeds the limit (5 min).
#
# Environment:
#   FIRST_PROOF_INSTALL   release (latest), release:vX.Y.Z, path:/abs/pgairlock; packages (#235) add methods
#                         in fp_install
#   FIRST_PROOF_DOC, FIRST_PROOF_HEADING   the document and the heading whose shell block is replayed
#   FIRST_PROOF_LIMIT_S   time limit in seconds (300)
#   FIRST_PROOF_OUT       output directory: first-proof.json, summary.md, work/ (default: a temporary directory)
#   FIRST_PROOF_LAB_NAME, FIRST_PROOF_LAB_PORT   move the lab (container name, host port) when the documented
#                         one is in use; the rewrite is listed in the summary. A lab container that already
#                         exists is never touched: the run refuses to start (exit 2).
#   FIRST_PROOF_REPO      repository to read and copy (default: this one)
# Exit: 0 within the limit, 1 a step failed or over the limit, 2 refused before starting.
set -uo pipefail

fp_root="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
fp_doc_lab_name="pgairlock-lab"
fp_doc_lab_port="55432"

# fp_extract DOC HEADING: prints "S<TAB>label" for each "# ..." comment and "C<TAB>command" for each command
# of the first shell block under HEADING (before the next heading of the same or a higher level).
fp_extract() {
  local doc="$1" heading="$2"
  [[ -r "$doc" ]] || { echo "first-proof: cannot read $doc" >&2; return 1; }
  awk -v h="$heading" '
    function flush_label(t) { sub(/^#[ \t]*/, "", t); sub(/(: | \().*$/, "", t); sub(/[.:]$/, "", t); print "S\t" t }
    !found { if ($0 == h) { found = 1; split(h, p, " "); level = length(p[1]) } next }
    !infence && /^#+ / { split($0, p, " "); if (length(p[1]) <= level) exit }
    !infence && /^[ \t]*```/ {
      if (done) next
      infence = 1; shell = ($0 ~ /^[ \t]*```(sh|bash|shell|console)[ \t]*$/); next
    }
    infence && /^[ \t]*```/ { infence = 0; if (shell) { done = 1; exit } next }
    infence && shell {
      line = $0; sub(/^[ \t]+/, "", line); sub(/[ \t]+$/, "", line)
      if (pending == "" && line == "") next
      if (pending == "" && line ~ /^#/) { flush_label(line); next }
      sub(/^\$ /, "", line)
      if (line ~ /\\$/) { sub(/[ \t]*\\$/, "", line); pending = pending line " "; next }
      print "C\t" pending line; pending = ""; got = 1
    }
    END { if (!found) { print "first-proof: heading not found: " h > "/dev/stderr"; exit 1 }
          if (!got) { print "first-proof: no shell block with commands under " h > "/dev/stderr"; exit 1 } }
  ' "$doc"
}

# fp_require STEPS: the block must still reach a proof.
fp_require() {
  local missing=() want
  for want in "pgairlock lab init" "pgairlock rehearse" "pgairlock prove"; do
    grep -qE "^C	${want}([^a-z-]|$)" "$1" || missing+=("$want")
  done
  if ((${#missing[@]})); then
    echo "first-proof: the documented block no longer runs: ${missing[*]}" >&2
    return 1
  fi
}

# fp_rewrite LINE: moves the documented lab name and port when FP_LAB_NAME / FP_LAB_PORT are set.
fp_rewrite() {
  local line="$1"
  case "$line" in pgairlock\ *) printf '%s\n' "$line"; return ;; esac
  [[ -n "${FP_LAB_NAME:-}" ]] && line="${line//$fp_doc_lab_name/$FP_LAB_NAME}"
  [[ -n "${FP_LAB_PORT:-}" ]] && line="${line//127.0.0.1:$fp_doc_lab_port:/127.0.0.1:$FP_LAB_PORT:}"
  printf '%s\n' "$line"
}

# fp_allowed_rc LINE: lint, rehearse and prove exit with the verdict (0 green, 1 red, 3 amber).
fp_allowed_rc() {
  case "$1" in
    "pgairlock lint "* | "pgairlock rehearse "* | "pgairlock prove "*) echo "0 1 3" ;;
    *) echo "0" ;;
  esac
}

fp_within_budget() { (($1 <= $2)); }

fp_fmt_ms() { LC_ALL=C awk -v ms="$1" 'BEGIN { s = ms / 1000; if (s < 60) printf "%.1f s\n", s; else printf "%d min %04.1f s\n", int(s / 60), s - 60 * int(s / 60) }'; }

fp_now_ms() {
  local n; n="$(date +%s%N 2>/dev/null)"
  if [[ "$n" =~ ^[0-9]+$ ]]; then echo $((n / 1000000)); else perl -MTime::HiRes=time -e 'printf "%d\n", time * 1000'; fi
}

# fp_parse_tag URL: the tag from the releases/latest redirect target.
fp_parse_tag() {
  [[ "$1" =~ /releases/tag/(v[0-9]+\.[0-9]+\.[0-9]+(-[0-9A-Za-z.]+)?)$ ]] || { echo "first-proof: no release tag in $1" >&2; return 1; }
  echo "${BASH_REMATCH[1]}"
}

fp_latest() {
  local url
  url="$(curl -fsSLI -o /dev/null -w '%{url_effective}' https://github.com/pgairlock/pgairlock/releases/latest)" || return 1
  fp_parse_tag "$url"
}

# fp_install METHOD: prints the path of an installed pgairlock binary. One branch per install method;
# the package managers of #235 (brew, npm, pip) are added here.
fp_install() {
  local method="$1" out path
  case "$method" in
    path:*)
      path="${method#path:}"
      [[ -x "$path" ]] || { echo "first-proof: $path is not an executable" >&2; return 1; }
      echo "$path" ;;
    release:v*)
      # The same download and checksum check as the GitHub Action.
      out="$(mktemp)"
      GITHUB_OUTPUT="$out" INPUT_BINARY_PATH='' INPUT_VERSION="${method#release:}" \
        bash "$fp_root/action/scripts/resolve-binary.sh" >&2 || { rm -f "$out"; return 1; }
      path="$(sed -n 's/^path=//p' "$out")"; rm -f "$out"
      echo "$path" ;;
    *) echo "first-proof: unknown install method $method (release, release:vX.Y.Z, path:/file)" >&2; return 1 ;;
  esac
}

# fp_summary RESULTS_JSON: the Markdown table for the job summary and the weekly report.
fp_summary() {
  local f="$1" rows
  rows="$(jq -r '.steps[] | [.name, (.ms | tostring), .status + (if .note != "" then ": " + .note else "" end)] | @tsv' "$f" |
    while IFS=$'\t' read -r name ms status; do echo "| $name | $(fp_fmt_ms "$ms") | $status |"; done)"
  local total first limit_min ok failure
  total="$(jq -r .total_ms "$f")"; first="$(jq -r '.first_proof_ms // 0' "$f")"
  limit_min="$(jq -r '.limit_ms / 60000 | floor' "$f")"; ok="$(jq -r .ok "$f")"; failure="$(jq -r .failure "$f")"
  echo "### First proof on a clean machine"
  echo
  echo "pgairlock $(jq -r .version "$f") (install: $(jq -r .install "$f"))$(jq -r 'if .rewrites != "" then "; lab moved: " + .rewrites else "" end' "$f")."
  echo
  echo "| Step | Time | Status |"
  echo "|---|---|---|"
  echo "$rows"
  if fp_within_budget "$total" "$(jq -r .limit_ms "$f")"; then
    echo "| **total** | **$(fp_fmt_ms "$total")** | within the $limit_min min limit |"
  else
    echo "| **total** | **$(fp_fmt_ms "$total")** | over the $limit_min min limit |"
  fi
  echo
  [[ "$first" != 0 ]] && echo "First proof after $(fp_fmt_ms "$first")."
  jq -r '.proofs[] | "- \(.file): \(.verdict)"' "$f"
  [[ "$ok" == true ]] || echo "**Failed:** $failure"
}

fp_main() {
  local repo="${FIRST_PROOF_REPO:-$fp_root}"
  local doc="${FIRST_PROOF_DOC:-$repo/README.md}" heading="${FIRST_PROOF_HEADING:-## 60-second demo}"
  local install="${FIRST_PROOF_INSTALL:-release}" limit_ms=$((${FIRST_PROOF_LIMIT_S:-300} * 1000))
  local out="${FIRST_PROOF_OUT:-}"
  [[ -n "$out" ]] || out="$(mktemp -d)"
  mkdir -p "$out"; out="$(cd "$out" && pwd)"
  export FP_LAB_NAME="${FIRST_PROOF_LAB_NAME:-}" FP_LAB_PORT="${FIRST_PROOF_LAB_PORT:-}"
  local lab="${FP_LAB_NAME:-$fp_doc_lab_name}"
  local work="$out/work" steps="$out/steps.tsv" timings="$out/timings.tsv"

  fp_extract "$doc" "$heading" > "$steps" || return 2
  fp_require "$steps" || return 2
  command -v docker >/dev/null || { echo "first-proof: docker is not on PATH" >&2; return 2; }
  if docker container inspect "$lab" >/dev/null 2>&1; then
    echo "first-proof: a container named $lab already exists; it is left alone. Set FIRST_PROOF_LAB_NAME and FIRST_PROOF_LAB_PORT to run beside it." >&2
    return 2
  fi
  if [[ "$install" == release ]]; then
    local v="${FIRST_PROOF_VERSION:-}"
    [[ -n "$v" ]] || v="$(fp_latest)" || { echo "first-proof: cannot resolve the latest release" >&2; return 2; }
    install="release:$v"
  fi

  # The fresh machine: a copy of the repository, an empty HOME, a PATH without developer toolchains.
  rm -rf "$work"; mkdir -p "$work/repo" "$work/home" "$work/bin"
  if git -C "$repo" rev-parse --git-dir >/dev/null 2>&1; then
    (cd "$repo" && git ls-files -z -co --exclude-standard | tar --null -T - -cf -) | tar -xf - -C "$work/repo"
  else
    cp -R "$repo/." "$work/repo/"
  fi
  local d f; d="$(dirname "$(command -v docker)")"
  ln -s "$d/docker" "$work/bin/docker"
  for f in "$d"/docker-credential-*; do [[ -e "$f" ]] && ln -s "$f" "$work/bin/"; done
  local path="$work/bin:/usr/bin:/bin:/usr/sbin:/sbin"
  local base_env=(HOME="$work/home" PATH="$path" TERM=dumb DOCKER_CONFIG="${DOCKER_CONFIG:-$HOME/.docker}")
  [[ -n "${DOCKER_HOST:-}" ]] && base_env+=(DOCKER_HOST="$DOCKER_HOST")
  local rewrites=""
  [[ -n "$FP_LAB_NAME" ]] && rewrites="$fp_doc_lab_name -> $FP_LAB_NAME"
  if [[ -n "$FP_LAB_PORT" ]]; then
    rewrites="${rewrites:+$rewrites, }$fp_doc_lab_port -> $FP_LAB_PORT"
    # The override the README documents for a taken port.
    base_env+=(PGAIRLOCK_LAB_PORT="$FP_LAB_PORT" PGAIRLOCK_LAB_DSN="postgres://postgres:lab@127.0.0.1:$FP_LAB_PORT/postgres?sslmode=disable")
  fi
  # A newcomer has no Go toolchain. Runner images may ship one in /usr/bin, so a stub
  # first on the clean PATH makes any documented use of go fail instead of the run
  # depending on the image.
  printf '#!/bin/sh\necho "first-proof: go is not available to a newcomer; a documented command needs it" >&2\nexit 127\n' > "$work/bin/go"
  chmod +x "$work/bin/go"
  fp_started=0 fp_lab="$lab"
  # shellcheck disable=SC2329,SC2317 # invoked by the trap
  fp_cleanup() { ((fp_started)) && docker rm -f -v "$fp_lab" >/dev/null 2>&1; true; }
  trap fp_cleanup EXIT

  local t0 total=0 first=0 failure="" version="${install#release:}" name ms rc
  [[ "$install" == path:* ]] && version="$("${install#path:}" version 2>/dev/null | head -1)" && version="${version#pgairlock }"
  : > "$timings"; : > "$work/env"
  record() { printf '%s\t%s\t%s\t%s\n' "$1" "$2" "$3" "$4" >> "$timings"; total=$((total + $2)); }

  # Step: install.
  name="install (${install%%:*})"; [[ "$install" == release:* ]] && name="install (release ${install#release:})"
  t0="$(fp_now_ms)"
  local bin; bin="$(fp_install "$install")"; rc=$?
  ms=$(($(fp_now_ms) - t0))
  if ((rc)) || [[ -z "$bin" ]]; then record "$name" "$ms" failed ""; failure="$name failed"
  else
    ln -s "$bin" "$work/bin/pgairlock"; record "$name" "$ms" ok ""
    fp_started=1
  fi

  # Steps: the documented block, one timed step per comment label.
  local hard=() labels=() kind text i
  command -v timeout >/dev/null && hard=(timeout "$((limit_ms / 1000 + 300))")
  fp_step() { env -i "${base_env[@]}" ${hard[@]+"${hard[@]}"} bash --noprofile --norc "$1" >&2; }
  if [[ -z "$failure" ]]; then
    local cur="" n=0
    while IFS=$'\t' read -r kind text; do
      if [[ "$kind" == S ]]; then n=$((n + 1)); labels+=("$text"); cur="$work/step$n.sh"; : > "$cur"; continue; fi
      [[ -n "$cur" ]] || { n=1; labels+=("step"); cur="$work/step1.sh"; : > "$cur"; }
      local line allowed; line="$(fp_rewrite "$text")"; allowed="$(fp_allowed_rc "$text")"
      {
        printf '%s\n' "$line"
        # shellcheck disable=SC2016 # $__rc expands when the step runs
        printf '__rc=$?; case " %s " in *" $__rc "*) ;; *) echo "first-proof: exit $__rc from: %s" >&2; exit 1 ;; esac\n' "$allowed" "${line//%/%%}"
      } >> "$cur"
    done < "$steps"
    for ((i = 1; i <= n; i++)); do
      { printf '. %q\ncd %q || exit 1\n' "$work/env" "$work/repo"; cat "$work/step$i.sh"
        printf "export -p | grep -vE '^declare -x (PWD|OLDPWD|SHLVL|_)(=|\$)' > %q\n" "$work/env"; } > "$work/run$i.sh"
      echo "::group::${labels[i - 1]}" >&2
      t0="$(fp_now_ms)"
      fp_step "$work/run$i.sh"; rc=$?
      ms=$(($(fp_now_ms) - t0))
      echo "::endgroup::" >&2
      if ((rc)); then record "${labels[i - 1]}" "$ms" failed ""; failure="step ${labels[i - 1]} failed (exit $rc)"; break; fi
      record "${labels[i - 1]}" "$ms" ok ""
      grep -qE '^pgairlock prove ' "$work/step$i.sh" && ((first == 0)) && first=$total
      if grep -qE '^pgairlock lab init( |$)' "$work/step$i.sh"; then
        # The documented recovery check, when the installed release has it.
        t0="$(fp_now_ms)"
        if env -i "${base_env[@]}" pgairlock --help 2>/dev/null | grep -qE '^[[:space:]]+doctor[[:space:]]'; then
          printf '. %q\ncd %q || exit 1\npgairlock doctor\n' "$work/env" "$work/repo" > "$work/doctor.sh"
          fp_step "$work/doctor.sh"; rc=$?
          ms=$(($(fp_now_ms) - t0))
          if ((rc)); then record doctor "$ms" failed "exit $rc"; failure="pgairlock doctor failed (exit $rc)"; break; fi
          record doctor "$ms" ok ""
        else
          record doctor 0 skipped "not in $version"
        fi
      fi
    done
  fi

  # Step: read every proof the block wrote.
  local proofs="[]" p verdict
  if [[ -z "$failure" ]]; then
    t0="$(fp_now_ms)"
    while read -r p; do
      verdict="$(jq -r '.verdict // empty' "$work/repo/$p" 2>/dev/null)"
      [[ "$verdict" =~ ^(green|amber|red)$ ]] || { failure="no verdict in $p"; break; }
      proofs="$(jq -c --arg f "$p" --arg v "$verdict" '. + [{file: $f, verdict: $v}]' <<<"$proofs")"
    done < <(sed -n 's/^C	pgairlock rehearse .*--out[ =]\([^ ]*\).*/\1/p' "$steps")
    ms=$(($(fp_now_ms) - t0))
    if [[ -n "$failure" ]]; then record "read the proof" "$ms" failed ""; else record "read the proof" "$ms" ok ""; fi
  fi

  local okj=true
  [[ -z "$failure" ]] || okj=false
  if [[ -z "$failure" ]] && ! fp_within_budget "$total" "$limit_ms"; then
    okj=false; failure="$(fp_fmt_ms "$total") is over the $((limit_ms / 60000)) min limit"
  fi
  jq -n --rawfile t "$timings" --argjson proofs "$proofs" --arg version "$version" --arg install "${install%%:*}" \
    --arg rewrites "$rewrites" --arg failure "$failure" --argjson ok "$okj" \
    --argjson total "$total" --argjson first "$first" --argjson limit "$limit_ms" '
    {version: $version, install: $install, limit_ms: $limit, total_ms: $total, first_proof_ms: $first, ok: $ok,
     failure: $failure, rewrites: $rewrites, proofs: $proofs,
     steps: [$t | split("\n")[] | select(length > 0) | split("\t") | {name: .[0], ms: (.[1] | tonumber), status: .[2], note: .[3]}]}' \
    > "$out/first-proof.json"
  fp_summary "$out/first-proof.json" | tee "$out/summary.md"
  [[ -n "${GITHUB_STEP_SUMMARY:-}" ]] && cat "$out/summary.md" >> "$GITHUB_STEP_SUMMARY"
  [[ "$okj" == true ]] || { echo "first-proof: $failure" >&2; return 1; }
}

if [[ "${BASH_SOURCE[0]}" == "$0" ]]; then
  fp_main "$@"
fi
