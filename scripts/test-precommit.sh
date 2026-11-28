#!/usr/bin/env bash
# Tests .githooks/pre-commit in a throwaway repository (needs Docker or gitleaks).
set -uo pipefail
root="$(cd "$(dirname "$0")/.." && pwd)"
mkdir -p "$HOME/.cache"; tmp="$(mktemp -d "$HOME/.cache/pgairlock-hooktest.XXXXXX")"; trap 'rm -rf "$tmp"' EXIT
export PGAIRLOCK_PRIVATE_PATTERNS='zz-forbidden-marker'
git -C "$tmp" init -q && git -C "$tmp" config user.email test@example.invalid && git -C "$tmp" config user.name test && mkdir -p "$tmp/scripts" && cp "$root/scripts/check-private.sh" "$tmp/scripts/"
fail=0
commit() { (cd "$tmp" && bash "$root/.githooks/pre-commit") >/dev/null 2>&1; }
echo "hello" > "$tmp/ok.txt"; git -C "$tmp" add ok.txt
commit && echo "ok   clean staged content passes" || { echo "FAIL clean content blocked"; fail=1; }
tok="ghp_$(head -c 200 /dev/urandom | base64 | tr -dc 'A-Za-z0-9' | head -c 36)"
printf 'token = "%s"\n' "$tok" > "$tmp/leak.txt"; git -C "$tmp" add leak.txt; printf 'clean\n' > "$tmp/leak.txt"   # secret only in the index
commit && { echo "FAIL index-only secret passed"; fail=1; } || echo "ok   index-only secret blocked"
git -C "$tmp" rm -q -f --cached leak.txt; commit || { echo "FAIL setup: clean index blocked"; fail=1; }
# A file whose NAME is a git pathspec magic must still be scanned.
tok5="ghp_$(head -c 200 /dev/urandom | base64 | tr -dc 'A-Za-z0-9' | head -c 36)"; printf 'token = "%s"\n' "$tok5" > "$tmp/:(exclude)*"; git -C "$tmp" add -- ":(literal):(exclude)*"
commit && { echo "FAIL pathspec-named file with secret passed"; fail=1; } || echo "ok   pathspec-magic file name is scanned"
git -C "$tmp" rm -q -f --cached -- ":(literal):(exclude)*"; rm -f "$tmp/:(exclude)*"
# Export failure must refuse the commit: a git wrapper that fails cat-file.
mkdir -p "$tmp/bin"; printf '#!/usr/bin/env bash\n[[ "$1" == cat-file ]] && exit 1\nexec %s "$@"\n' "$(command -v git)" > "$tmp/bin/git"; chmod +x "$tmp/bin/git"
echo "more" > "$tmp/ok2.txt"; git -C "$tmp" add ok2.txt
(cd "$tmp" && PATH="$tmp/bin:$PATH" bash "$root/.githooks/pre-commit") >/dev/null 2>&1 && { echo "FAIL export failure passed"; fail=1; } || echo "ok   export failure refuses commit"
# Type change (symlink -> regular file holding a token) must be scanned.
git -C "$tmp" commit -q -m init --no-verify; ln -s ok.txt "$tmp/link"; git -C "$tmp" add link; git -C "$tmp" commit -q -m link --no-verify
rm "$tmp/link"; tok2="ghp_$(head -c 200 /dev/urandom | base64 | tr -dc 'A-Za-z0-9' | head -c 36)"; printf 'token = "%s"\n' "$tok2" > "$tmp/link"; git -C "$tmp" add link
commit && { echo "FAIL type-changed file with secret passed"; fail=1; } || echo "ok   type-changed file is scanned"
git -C "$tmp" reset -q HEAD link; rm -f "$tmp/link"; git -C "$tmp" checkout -q -- link 2>/dev/null || true
# No scanner available: refuse unless explicitly overridden; override never hides a scanner finding.
mkdir -p "$tmp/noscan"; printf '#!/usr/bin/env bash\nexit 1\n' > "$tmp/noscan/docker"; chmod +x "$tmp/noscan/docker"
echo "x" > "$tmp/ok3.txt"; git -C "$tmp" add ok3.txt
noscan_path="$tmp/noscan:$(dirname "$(command -v git)"):/usr/bin:/bin"
(cd "$tmp" && PATH="$noscan_path" bash "$root/.githooks/pre-commit") >/dev/null 2>&1 && { echo "FAIL missing scanner did not refuse"; fail=1; } || echo "ok   missing scanner refuses commit"
(cd "$tmp" && PATH="$noscan_path" PGAIRLOCK_ALLOW_UNSCANNED=1 bash "$root/.githooks/pre-commit") >/dev/null 2>&1 && echo "ok   explicit override allows unscanned commit" || { echo "FAIL override did not allow"; fail=1; }
printf 'token = "%s"\n' "$tok2" > "$tmp/leak2.txt"; git -C "$tmp" add leak2.txt
(cd "$tmp" && PGAIRLOCK_ALLOW_UNSCANNED=1 bash "$root/.githooks/pre-commit") >/dev/null 2>&1 && { echo "FAIL override hid a scanner finding"; fail=1; } || echo "ok   override never hides a finding"
git -C "$tmp" rm -q -f --cached leak2.txt; rm -f "$tmp/leak2.txt"
# A docker whose bind mount is empty (sees nothing) must refuse.
mkdir -p "$tmp/emptymount"; printf '#!/usr/bin/env bash\n[[ "$1" == info ]] && exit 0\n[[ " $* " == *" cat "* || " $* " == *"--entrypoint cat"* ]] && exit 1\nexit 0\n' > "$tmp/emptymount/docker"; chmod +x "$tmp/emptymount/docker"
echo "y" > "$tmp/ok4.txt"; git -C "$tmp" add ok4.txt
(cd "$tmp" && PATH="$tmp/emptymount:$(dirname "$(command -v git)"):/usr/bin:/bin" bash "$root/.githooks/pre-commit") >/dev/null 2>&1 && { echo "FAIL empty bind mount passed"; fail=1; } || echo "ok   empty bind mount refuses commit"
commit || { echo "FAIL setup: index not clean before sentinel test"; fail=1; }
# A staged file named like the sentinel must still be scanned.
tok3="ghp_$(head -c 200 /dev/urandom | base64 | tr -dc 'A-Za-z0-9' | head -c 36)"; printf 'token = "%s"\n' "$tok3" > "$tmp/sentinel"; git -C "$tmp" add sentinel
commit && { echo "FAIL secret in a file named sentinel passed"; fail=1; } || echo "ok   file named like the sentinel is scanned"
git -C "$tmp" rm -q -f --cached sentinel; rm -f "$tmp/sentinel"
# A symlink whose TARGET TEXT is a token must be rejected.
tok4="ghp_$(head -c 200 /dev/urandom | base64 | tr -dc 'A-Za-z0-9' | head -c 36)"; ln -s "$tok4" "$tmp/token.link"; git -C "$tmp" add token.link
commit && { echo "FAIL symlink with token target passed"; fail=1; } || echo "ok   symlink whose target text is a token is blocked"
git -C "$tmp" rm -q -f --cached token.link; rm -f "$tmp/token.link"
# A clean staged symlink is exported and counted.
ln -s ok.txt "$tmp/link2"; git -C "$tmp" add link2
commit && echo "ok   clean staged symlink passes" || { echo "FAIL clean symlink refused"; fail=1; }
git -C "$tmp" commit -q -m link2 --no-verify
# A go.sum with module hashes passes: the export keeps the path, so the scanner's go.sum allowlist applies.
# Hashes are generated (random, h1: base64 of 32 bytes like real module hashes) so this script itself holds none.
h1() { printf 'h1:%s' "$(head -c 32 /dev/urandom | base64 | tr -d '\n')"; }
for m in github.com/jackc/pgx/v5@v5.13.0 github.com/modelcontextprotocol/go-sdk@v1.8.0 golang.org/x/oauth2@v0.35.0 golang.org/x/sync@v0.25.0; do
  printf '%s %s %s\n%s %s/go.mod %s\n' "${m%@*}" "${m#*@}" "$(h1)" "${m%@*}" "${m#*@}" "$(h1)"
done > "$tmp/go.sum"
git -C "$tmp" add go.sum
commit && echo "ok   staged go.sum with module hashes passes" || { echo "FAIL go.sum with module hashes blocked"; fail=1; }
git -C "$tmp" rm -q -f --cached go.sum; rm -f "$tmp/go.sum"
# A secret in a nested path is still found after the path-keeping export.
mkdir -p "$tmp/deep/dir"; tok6="ghp_$(head -c 200 /dev/urandom | base64 | tr -dc 'A-Za-z0-9' | head -c 36)"; printf 'token = "%s"\n' "$tok6" > "$tmp/deep/dir/conf.txt"; git -C "$tmp" add deep/dir/conf.txt
commit && { echo "FAIL secret in a nested path passed"; fail=1; } || echo "ok   nested path is exported and scanned"
git -C "$tmp" rm -q -f --cached deep/dir/conf.txt; rm -rf "$tmp/deep"
# A crafted staged path with a `..` component or an absolute path is refused (git wrapper fakes the listing).
echo "z" > "$tmp/ok5.txt"; git -C "$tmp" add ok5.txt
blob="$(git -C "$tmp" rev-parse :ok5.txt)"
for bad in "../escape.txt" "a/../../escape.txt" "/abs/escape.txt"; do
  mkdir -p "$tmp/fakegit"
  printf '#!/usr/bin/env bash\nif [[ "$1" == diff ]]; then printf ":000000 100644 %s %s A\\0%s\\0" "%s" "%s" "%s"; exit 0; fi\nexec %s "$@"\n' \
    "%s" "%s" "%s" "0000000000000000000000000000000000000000" "$blob" "$bad" "$(command -v git)" > "$tmp/fakegit/git"
  chmod +x "$tmp/fakegit/git"
  (cd "$tmp" && PATH="$tmp/fakegit:$PATH" bash "$root/.githooks/pre-commit") >/dev/null 2>&1 && { echo "FAIL path '$bad' accepted"; fail=1; } || echo "ok   path '$bad' refused"
  [[ ! -e "$(dirname "$tmp")/escape.txt" && ! -e /abs/escape.txt ]] || { echo "FAIL a file was written outside the export directory"; fail=1; }
done
git -C "$tmp" rm -q -f --cached ok5.txt; rm -f "$tmp/ok5.txt"
exit $fail
