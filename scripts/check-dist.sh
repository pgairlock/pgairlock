#!/usr/bin/env bash
# Checks a GoReleaser dist/ against the contract the GitHub Action relies on, then resolves the
# binary from it through action/scripts/resolve-binary.sh (file:// base URL) and runs `pgairlock version`.
# Usage: scripts/check-dist.sh [dist-dir]   (default: dist)
set -euo pipefail
root="$(cd "$(dirname "$0")/.." && pwd)"
dist="$(cd "${1:-dist}" && pwd)"
fails=0
bad() { echo "::error::$1" >&2; fails=$((fails + 1)); }

version="$(sed -n 's/.*"version": *"\([^"]*\)".*/\1/p' "$dist/metadata.json" | head -n 1)"
if [[ -z "$version" ]]; then
  echo "::error::no version in $dist/metadata.json" >&2
  exit 1
fi
echo "dist version: $version"

[[ -s "$dist/checksums.txt" ]] || bad "missing $dist/checksums.txt"

for platform in linux_amd64 linux_arm64 darwin_amd64 darwin_arm64; do
  archive="pgairlock_${version}_${platform}.tar.gz"
  if [[ ! -f "$dist/$archive" ]]; then
    bad "missing archive $archive"
    continue
  fi
  # The Action extracts exactly "pgairlock" from the archive root.
  tar -tzf "$dist/$archive" | grep -qx 'pgairlock' || bad "$archive has no pgairlock at the root"
  grep -q "  $archive\$" "$dist/checksums.txt" || bad "$archive is not listed in checksums.txt"
done
for arch in amd64 arm64; do
  [[ -f "$dist/pgairlock_${version}_windows_${arch}.zip" ]] || bad "missing archive pgairlock_${version}_windows_${arch}.zip"
done

if (( fails > 0 )); then
  echo "$fails dist check(s) failed" >&2
  exit 1
fi

# End to end: the Action's resolver downloads <base>/v<version>/<archive> and checksums.txt.
tmp="$(mktemp -d)"
trap 'rm -rf "$tmp"' EXIT
mkdir -p "$tmp/releases"
ln -s "$dist" "$tmp/releases/v$version"
out="$tmp/github-output"
: > "$out"
GITHUB_OUTPUT="$out" RUNNER_TEMP="$tmp/runner" INPUT_BINARY_PATH="" INPUT_VERSION="v$version" \
  PGAIRLOCK_RELEASE_BASE_URL="file://$tmp/releases" bash "$root/action/scripts/resolve-binary.sh"
bin="$(sed -n 's/^path=//p' "$out" | tail -n 1)"
got="$("$bin" version)"
echo "resolved $bin: $got"
if [[ "$got" != "pgairlock $version" ]]; then
  echo "::error::resolved binary reports '$got', want 'pgairlock $version'" >&2
  exit 1
fi
echo "dist OK: archives, checksums and the Action's resolver agree on $version"
