#!/usr/bin/env bash
# Tests .githooks/pre-commit in a throwaway repository (needs Docker or gitleaks).
set -uo pipefail
root="$(cd "$(dirname "$0")/.." && pwd)"
mkdir -p "$HOME/.cache"; tmp="$(mktemp -d "$HOME/.cache/pgairlock-hooktest.XXXXXX")"; trap 'rm -rf "$tmp"' EXIT
export PGAIRLOCK_PRIVATE_PATTERNS='zz-forbidden-marker'
git -C "$tmp" init -q && mkdir -p "$tmp/scripts" && cp "$root/scripts/check-private.sh" "$tmp/scripts/"
fail=0
commit() { (cd "$tmp" && bash "$root/.githooks/pre-commit") >/dev/null 2>&1; }
echo "hello" > "$tmp/ok.txt"; git -C "$tmp" add ok.txt
commit && echo "ok   clean staged content passes" || { echo "FAIL clean content blocked"; fail=1; }
tok="ghp_$(LC_ALL=C tr -dc 'A-Za-z0-9' </dev/urandom | head -c 36)"
printf 'token = "%s"\n' "$tok" > "$tmp/leak.txt"; git -C "$tmp" add leak.txt; printf 'clean\n' > "$tmp/leak.txt"   # secret only in the index
commit && { echo "FAIL index-only secret passed"; fail=1; } || echo "ok   index-only secret blocked"
git -C "$tmp" rm -q -f --cached leak.txt; commit || { echo "FAIL setup: clean index blocked"; fail=1; }
# Export failure must refuse the commit: a git wrapper that fails checkout-index.
mkdir -p "$tmp/bin"; printf '#!/usr/bin/env bash\n[[ "$1" == checkout-index ]] && exit 1\nexec %s "$@"\n' "$(command -v git)" > "$tmp/bin/git"; chmod +x "$tmp/bin/git"
echo "more" > "$tmp/ok2.txt"; git -C "$tmp" add ok2.txt
(cd "$tmp" && PATH="$tmp/bin:$PATH" bash "$root/.githooks/pre-commit") >/dev/null 2>&1 && { echo "FAIL export failure passed"; fail=1; } || echo "ok   export failure refuses commit"
exit $fail
