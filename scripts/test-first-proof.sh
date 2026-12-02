#!/usr/bin/env bash
# shellcheck disable=SC2015 # ok and bad always succeed, so A && ok || bad is an if-then-else here
# Tests scripts/first-proof.sh without Docker or the network: docs extraction, the lab rewrite, exit-code
# rules, the time budget, the summary, the install plug-ins and a full run with fake docker and pgairlock.
set -uo pipefail
root="$(cd "$(dirname "$0")/.." && pwd)"
tmp="$(mktemp -d)"; trap 'rm -rf "$tmp"' EXIT
# shellcheck source=scripts/first-proof.sh
source "$root/scripts/first-proof.sh" || { echo "FAIL cannot source scripts/first-proof.sh"; exit 1; }
fail=0
ok() { echo "ok   $1"; }
bad() { echo "FAIL $1"; fail=1; }
eq() { if [[ "$1" == "$2" ]]; then ok "$3"; else bad "$3"; printf '  want: %q\n  got:  %q\n' "$2" "$1"; fi; }

# --- docs extraction: the commands come from the document, never from this script ---
cat > "$tmp/doc.md" <<'EOF'
# Title

## Install

```sh
pgairlock version
```

## 60-second demo

Prose with `pgairlock doctor` in a code span is not a command.

```sh
# 1. The lab: a local Postgres (127.0.0.1:55432).
docker run -d --name pgairlock-lab -p 127.0.0.1:55432:5432 -e POSTGRES_PASSWORD=lab postgres:17
until docker exec pgairlock-lab pg_isready -U postgres; do sleep 1; done

# 2. Demo template (2,000,000 rows) and roles.
pgairlock lab init \
  --rows 10

# 3. Rehearse: and prove.
pgairlock rehearse --file docs/demo/V7__customer_idx.sql --out proof.json
pgairlock prove --proof proof.json --format md
```

```sh
echo second block is not part of the demo
```

## Other
EOF
want=$'S\t1. The lab\nC\tdocker run -d --name pgairlock-lab -p 127.0.0.1:55432:5432 -e POSTGRES_PASSWORD=lab postgres:17\nC\tuntil docker exec pgairlock-lab pg_isready -U postgres; do sleep 1; done\nS\t2. Demo template\nC\tpgairlock lab init --rows 10\nS\t3. Rehearse\nC\tpgairlock rehearse --file docs/demo/V7__customer_idx.sql --out proof.json\nC\tpgairlock prove --proof proof.json --format md'
eq "$(fp_extract "$tmp/doc.md" "## 60-second demo")" "$want" "extracts the first shell block under the heading, labels from comments, joins continuations"
fp_extract "$tmp/doc.md" "## Missing" >/dev/null 2>&1 && bad "missing heading fails" || ok "missing heading fails"
fp_extract "$tmp/doc.md" "## Other" >/dev/null 2>&1 && bad "heading without a shell block fails" || ok "heading without a shell block fails"
fp_extract "$root/README.md" "## 60-second demo" > "$tmp/readme.steps" || bad "README demo block extracts"
fp_require "$tmp/readme.steps" >/dev/null && ok "README demo block has lab init, rehearse and prove" || bad "README demo block misses a first-proof command"
grep -v 'pgairlock prove' "$tmp/readme.steps" > "$tmp/noprove.steps"
out="$(fp_require "$tmp/noprove.steps" 2>&1)" && bad "a block without prove is refused" \
  || { [[ "$out" == *"pgairlock prove"* ]] && ok "a block without prove is refused and named" || bad "refusal names prove: $out"; }

# --- the documented commands run verbatim unless the lab is moved, and every rewrite is visible ---
line='docker run -d --name pgairlock-lab -p 127.0.0.1:55432:5432 -e POSTGRES_PASSWORD=lab postgres:17'
eq "$(FP_LAB_NAME='' FP_LAB_PORT='' fp_rewrite "$line")" "$line" "no override: the line is replayed exactly"
eq "$(FP_LAB_NAME=fp-lab FP_LAB_PORT=55499 fp_rewrite "$line")" \
  'docker run -d --name fp-lab -p 127.0.0.1:55499:5432 -e POSTGRES_PASSWORD=lab postgres:17' "override moves name and port"
eq "$(FP_LAB_NAME=fp-lab FP_LAB_PORT=55499 fp_rewrite 'until docker exec pgairlock-lab pg_isready -U postgres; do sleep 1; done')" \
  'until docker exec fp-lab pg_isready -U postgres; do sleep 1; done' "override reaches docker exec"
eq "$(FP_LAB_NAME=fp-lab FP_LAB_PORT=55499 fp_rewrite 'pgairlock prove --proof proof.json')" 'pgairlock prove --proof proof.json' "pgairlock lines are untouched"

# --- exit codes: lint, rehearse and prove exit with the verdict; everything else must exit 0 ---
eq "$(fp_allowed_rc 'pgairlock rehearse --file x.sql --out p.json')" "0 1 3" "rehearse may exit with a verdict"
eq "$(fp_allowed_rc 'pgairlock prove --proof p.json --format md')" "0 1 3" "prove may exit with a verdict"
eq "$(fp_allowed_rc 'pgairlock lint x.sql')" "0 1 3" "lint may exit with findings"
eq "$(fp_allowed_rc 'pgairlock lab init')" "0" "lab init must succeed"
eq "$(fp_allowed_rc 'docker run -d postgres:17')" "0" "docker must succeed"

# --- the budget ---
fp_within_budget 299999 300000 && ok "under the limit passes" || bad "under the limit passes"
fp_within_budget 300000 300000 && ok "exactly the limit passes" || bad "exactly the limit passes"
fp_within_budget 300001 300000 && bad "over the limit fails" || ok "over the limit fails"
eq "$(fp_fmt_ms 2345)" "2.3 s" "seconds"
eq "$(fp_fmt_ms 125400)" "2 min 05.4 s" "minutes"
eq "$(fp_parse_tag 'https://github.com/pgairlock/pgairlock/releases/tag/v0.2.0')" "v0.2.0" "latest release tag from the redirect"
fp_parse_tag 'https://github.com/pgairlock/pgairlock/releases' >/dev/null 2>&1 && bad "no tag fails" || ok "no tag fails"

# --- the summary ---
cat > "$tmp/res.json" <<'EOF'
{"version":"v0.2.0","install":"release","limit_ms":300000,"total_ms":125400,"first_proof_ms":98000,"ok":true,"failure":"",
 "rewrites":"","steps":[{"name":"install (release v0.2.0)","ms":2345,"status":"ok","note":""},
 {"name":"1. The lab","ms":12000,"status":"ok","note":""},{"name":"doctor","ms":0,"status":"skipped","note":"not in v0.2.0"}],
 "proofs":[{"file":"proof.json","verdict":"red"}]}
EOF
s="$(fp_summary "$tmp/res.json")"
for want in "| install (release v0.2.0) | 2.3 s | ok |" "| doctor | 0.0 s | skipped: not in v0.2.0 |" \
  "| **total** | **2 min 05.4 s** | within the 5 min limit |" "First proof after 1 min 38.0 s" "proof.json: red"; do
  [[ "$s" == *"$want"* ]] && ok "summary: $want" || { bad "summary: $want"; echo "$s"; }
done
jq '.ok=false | .total_ms=300500 | .failure="over the 5 min limit"' "$tmp/res.json" > "$tmp/over.json"
s="$(fp_summary "$tmp/over.json")"
[[ "$s" == *"| **total** | **5 min 00.5 s** | over the 5 min limit |"* ]] && ok "summary flags an overrun" || { bad "summary flags an overrun"; echo "$s"; }

# --- install plug-ins ---
mkdir -p "$tmp/bin"; printf '#!/bin/sh\nexit 0\n' > "$tmp/bin/pg"; chmod +x "$tmp/bin/pg"
eq "$(fp_install "path:$tmp/bin/pg")" "$tmp/bin/pg" "path: install uses a local binary"
fp_install "path:$tmp/nope" >/dev/null 2>&1 && bad "path: a missing binary fails" || ok "path: a missing binary fails"
fp_install "brew" >/dev/null 2>&1 && bad "an unknown method fails" || ok "an unknown method fails"
# release: the archive is verified against checksums.txt by action/scripts/resolve-binary.sh
case "$(uname -s)/$(uname -m)" in
  Linux/x86_64) plat=linux_amd64 ;; Linux/aarch64 | Linux/arm64) plat=linux_arm64 ;;
  Darwin/arm64) plat=darwin_arm64 ;; *) plat=darwin_amd64 ;;
esac
mkdir -p "$tmp/rel/v9.9.9" "$tmp/pkg"; cp "$tmp/bin/pg" "$tmp/pkg/pgairlock"
tar -czf "$tmp/rel/v9.9.9/pgairlock_9.9.9_$plat.tar.gz" -C "$tmp/pkg" pgairlock
sum() { if command -v sha256sum >/dev/null; then sha256sum "$1"; else shasum -a 256 "$1"; fi | awk '{print $1}'; }
echo "$(sum "$tmp/rel/v9.9.9/pgairlock_9.9.9_$plat.tar.gz")  pgairlock_9.9.9_$plat.tar.gz" > "$tmp/rel/v9.9.9/checksums.txt"
got="$(PGAIRLOCK_RELEASE_BASE_URL="file://$tmp/rel" RUNNER_TEMP="$tmp/rt1" fp_install release:v9.9.9 2>/dev/null)"
[[ -x "$got" && "$got" == "$tmp/rt1/"* ]] && ok "release: verified archive installs" || bad "release: verified archive installs ($got)"
echo "$(printf '0%.0s' {1..64})  pgairlock_9.9.9_$plat.tar.gz" > "$tmp/rel/v9.9.9/checksums.txt"
PGAIRLOCK_RELEASE_BASE_URL="file://$tmp/rel" RUNNER_TEMP="$tmp/rt2" fp_install release:v9.9.9 >/dev/null 2>&1 \
  && bad "release: checksum mismatch fails" || ok "release: checksum mismatch fails"

# --- a full run with fake docker and pgairlock on a fixture document ---
mkdir -p "$tmp/fake" "$tmp/repo/docs/demo"
cat > "$tmp/fake/docker" <<'EOF'
#!/bin/sh
echo "docker $*" >> "$FAKE_LOG"
case "$1" in
  container) [ -f "$FAKE_STATE/$(echo "$*" | awk '{print $NF}')" ] ;;
  run) for a in "$@"; do [ "$prev" = --name ] && touch "$FAKE_STATE/$a"; prev="$a"; done ;;
  rm) for a in "$@"; do rm -f "$FAKE_STATE/$a"; done ;;
  *) exit 0 ;;
esac
EOF
cat > "$tmp/fake/pgairlock" <<'EOF'
#!/bin/sh
echo "pgairlock $* HOME=$HOME DSN=${PGAIRLOCK_LAB_DSN:-} GO=$(command -v go || echo none)" >> "$FAKE_LOG"
case "$1" in
  rehearse) out=""; while [ $# -gt 0 ]; do [ "$1" = --out ] && out="$2"; shift; done
    echo '{"verdict":"red"}' > "$out"; exit 1 ;;
  prove) echo "# Change Proof"; exit 1 ;;
  --help) echo "  doctor      Check the lab read-only"; exit 0 ;;
  doctor) echo "doctor ok"; exit 0 ;;
  *) exit 0 ;;
esac
EOF
for f in docker pgairlock; do # the steps run under env -i: the fakes carry their own paths
  { echo '#!/bin/sh'; echo "FAKE_LOG='$tmp/log' FAKE_STATE='$tmp/state'"; tail -n +2 "$tmp/fake/$f"; } > "$tmp/fake/$f.x"
  mv "$tmp/fake/$f.x" "$tmp/fake/$f"; chmod +x "$tmp/fake/$f"
done
cat > "$tmp/repo/README.md" <<'EOF'
## 60-second demo

```sh
# 1. The lab.
docker run -d --name pgairlock-lab -p 127.0.0.1:55432:5432 postgres:17
export DEMO_MARK=carried

# 2. Template.
pgairlock lab init
echo "$DEMO_MARK" > mark.txt

# 3. Proof.
pgairlock rehearse --file docs/demo/V7.sql --out proof.json
pgairlock prove --proof proof.json --format md
```
EOF
echo 'select 1;' > "$tmp/repo/docs/demo/V7.sql"
mkdir -p "$tmp/state"
run_fp() { FAKE_LOG="$tmp/log" FAKE_STATE="$tmp/state" PATH="$tmp/fake:$PATH" FIRST_PROOF_REPO="$tmp/repo" \
  FIRST_PROOF_INSTALL="path:$tmp/fake/pgairlock" FIRST_PROOF_OUT="$tmp/out" GITHUB_STEP_SUMMARY="$tmp/summary.md" "$@" \
  bash "$root/scripts/first-proof.sh" > "$tmp/stdout" 2>&1; }
: > "$tmp/log"; : > "$tmp/summary.md"
run_fp env FIRST_PROOF_LAB_NAME=fp-test FIRST_PROOF_LAB_PORT=55499; rc=$?
[[ $rc == 0 ]] && ok "full run passes" || { bad "full run passes (rc $rc)"; cat "$tmp/stdout"; }
grep -q -- "docker run -d --name fp-test -p 127.0.0.1:55499:5432 postgres:17" "$tmp/log" && ok "the lab runs under the override" || bad "the lab runs under the override"
grep -q "pgairlock lab init HOME=$tmp/out/work/home DSN=postgres://postgres:lab@127.0.0.1:55499/postgres?sslmode=disable GO=$tmp/out/work/bin/go" "$tmp/log" \
  && ok "steps run with a fresh HOME, the documented port override and no Go toolchain" || { bad "fresh HOME, DSN, no go"; cat "$tmp/log"; }
! "$tmp/out/work/bin/go" version >/dev/null 2>&1 && ok "go on the clean PATH is a failing stub" || bad "go on the clean PATH is a failing stub"
[[ "$(cat "$tmp/out/work/repo/mark.txt" 2>/dev/null)" == carried ]] && ok "exports carry from one step to the next" || bad "exports carry from one step to the next"
grep -q "docker rm -f -v fp-test" "$tmp/log" && ok "the test lab is removed afterwards" || bad "the test lab is removed afterwards"
jq -e '.ok and (.steps | map(.name) == ["install (path)","1. The lab","2. Template","doctor","3. Proof","read the proof"]) and .proofs == [{"file":"proof.json","verdict":"red"}] and .first_proof_ms > 0 and (.rewrites | test("fp-test"))' \
  "$tmp/out/first-proof.json" >/dev/null && ok "results JSON lists steps, proofs and rewrites" || { bad "results JSON"; cat "$tmp/out/first-proof.json"; }
grep -qF "| **total** |" "$tmp/summary.md" && ok "timings go to the job summary" || bad "timings go to the job summary"

: > "$tmp/log"
run_fp env FIRST_PROOF_LAB_NAME=fp-test FIRST_PROOF_LAB_PORT=55499 FIRST_PROOF_LIMIT_S=0; rc=$?
[[ $rc == 1 ]] && grep -q "over the 0 min limit" "$tmp/stdout" && ok "over budget fails" || { bad "over budget fails (rc $rc)"; cat "$tmp/stdout"; }

touch "$tmp/state/pgairlock-lab"; : > "$tmp/log"
run_fp env; rc=$?
[[ $rc == 2 ]] && ! grep -q "docker rm" "$tmp/log" && ok "an existing lab container is refused and never removed" || { bad "existing lab refused (rc $rc)"; cat "$tmp/log"; }
rm -f "$tmp/state/pgairlock-lab"

sed -i.bak 's/^pgairlock lab init$/pgairlock lab init; false/' "$tmp/repo/README.md"; : > "$tmp/log"
run_fp env FIRST_PROOF_LAB_NAME=fp-test FIRST_PROOF_LAB_PORT=55499; rc=$?
[[ $rc == 1 ]] && grep -q "2. Template" "$tmp/stdout" && grep -q "docker rm -f -v fp-test" "$tmp/log" \
  && ok "a failing documented command fails the run, names the step and still cleans up" || { bad "failing command (rc $rc)"; cat "$tmp/stdout"; }
exit $fail
