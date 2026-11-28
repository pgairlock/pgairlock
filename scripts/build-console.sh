#!/usr/bin/env bash
# Builds the web console and copies it to internal/webdist/dist for `go build -tags webdist`.
# Without a console source tree (web/package.json) it writes a placeholder page, so release
# builds never fail for lack of the console.
set -euo pipefail
root="$(cd "$(dirname "$0")/.." && pwd)"
dest="$root/internal/webdist/dist"
rm -rf "$dest"
mkdir -p "$dest"
if [[ -f "$root/web/package.json" ]]; then
  (cd "$root/web" && pnpm install --frozen-lockfile && pnpm build)
  cp -R "$root/web/dist/." "$dest/"
  echo "build-console: embedded web/dist"
else
  cat > "$dest/index.html" <<'HTML'
<!doctype html>
<html lang="en"><head><meta charset="utf-8"><title>pgairlock</title></head>
<body><main><h1>pgairlock</h1><p>This build does not include the web console. The REST API is available under /api.</p></main></body></html>
HTML
  echo "build-console: no web/package.json; embedded a placeholder page"
fi
