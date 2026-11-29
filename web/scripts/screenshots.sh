#!/usr/bin/env bash
# Builds the console on the fixtures Api, serves the static build and captures prototype screenshots
# (headless Chromium). Output: ../.ai/prototypes/change-request/*.png. Requires Playwright's Chromium
# (npx playwright install chromium).
set -euo pipefail
here="$(cd "$(dirname "$0")/.." && pwd)"
out="$here/../.ai/prototypes/change-request"
port="${PORT:-4173}"
pw="npx -y playwright@${PLAYWRIGHT_VERSION:-1.65.1}"
mkdir -p "$out"
cd "$here"
VITE_PGAIRLOCK_FIXTURES=1 pnpm build >/dev/null
pnpm exec vite preview --port "$port" --strictPort >/dev/null 2>&1 &
server=$!
trap 'kill "$server" 2>/dev/null || true' EXIT
for _ in $(seq 1 50); do curl -fsS "http://127.0.0.1:$port/console/" >/dev/null 2>&1 && break; sleep 0.2; done

shot() { # name path [extra playwright args]
  local name="$1" path="$2"; shift 2
  $pw screenshot --browser chromium --viewport-size "1280,800" --wait-for-timeout 500 "$@" "http://127.0.0.1:$port/console$path" "$out/$name.png" >/dev/null
  echo "wrote $out/$name.png"
}

for v in red:CR-1 amber:CR-2 green:CR-3; do
  shot "proof-${v%%:*}-above-fold" "/changes/${v#*:}?as=dba"
  shot "proof-${v%%:*}-full" "/changes/${v#*:}?as=dba" --full-page
done
shot "proof-amber-author-disabled" "/changes/CR-2?as=dba-author"
shot "proof-green-dark" "/changes/CR-3?as=dba" --color-scheme dark
shot "queue" "/changes?as=dba"
shot "login" "/login"
