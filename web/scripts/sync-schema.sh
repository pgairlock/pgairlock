#!/usr/bin/env bash
# Copies the public JSON Schemas and the proof examples into the console.
# Source: $SCHEMA_DIR, or ../schema relative to web/ when it contains proof.v1.json.
# Without a source the committed copies are kept unchanged (exit 0).
# After copying, regenerate TypeScript types with `pnpm gen:types`.
set -euo pipefail
here="$(cd "$(dirname "$0")/.." && pwd)"
src="${SCHEMA_DIR:-$here/../schema}"
if [[ ! -f "$src/proof.v1.json" ]]; then
  echo "sync-schema: no schema source at $src; keeping committed copies" >&2
  exit 0
fi
mkdir -p "$here/src/schema" "$here/src/fixtures"
for f in proof.v1.json observation.v1.json attack-params.v1.json change-request.v1.json envelope.v1.json manifest.v1.json proof.v2.json manifest.v2.json; do
  cp "$src/$f" "$here/src/schema/$f"
done
for v in red amber green; do
  cp "$src/examples/proof-$v.json" "$here/src/fixtures/proof-$v.json"
done
echo "sync-schema: copied schemas and proof examples from $src"
