#!/usr/bin/env bash
# Builds the web console and a pgairlock binary with it embedded (same origin as the API).
# Output: bin/pgairlock
set -euo pipefail
root="$(cd "$(dirname "$0")/.." && pwd)"
cd "$root/web"
pnpm install --frozen-lockfile
pnpm build
cd "$root"
mkdir -p bin
go build -tags webdist -o bin/pgairlock ./cmd/pgairlock
echo "built bin/pgairlock with the console embedded"
