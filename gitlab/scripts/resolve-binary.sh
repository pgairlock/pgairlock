#!/usr/bin/env bash
# Resolves the pgairlock binary and prints its path: PGAIRLOCK_BINARY_PATH (built earlier in
# the job or baked into the image) or PGAIRLOCK_VERSION (GitHub release, verified against the
# release checksums.txt). Adapted from action/scripts/resolve-binary.sh.
set -euo pipefail

if [[ -n "${PGAIRLOCK_BINARY_PATH:-}" ]]; then
  if [[ ! -x "$PGAIRLOCK_BINARY_PATH" ]]; then
    echo "pgairlock: binary_path '$PGAIRLOCK_BINARY_PATH' is not an executable file" >&2
    exit 1
  fi
  echo "$PGAIRLOCK_BINARY_PATH"
  exit 0
fi

version="${PGAIRLOCK_VERSION:-}"
if [[ -z "$version" ]]; then
  echo "pgairlock: set the version input (release) or binary_path (local build)" >&2
  exit 1
fi
if [[ ! "$version" =~ ^v[0-9]+\.[0-9]+\.[0-9]+(-[0-9A-Za-z.]+)?$ ]]; then
  echo "pgairlock: version must look like v0.1.0" >&2
  exit 1
fi

case "$(uname -s)/$(uname -m)" in
  Linux/x86_64) platform=linux_amd64 ;;
  Linux/aarch64 | Linux/arm64) platform=linux_arm64 ;;
  Darwin/arm64) platform=darwin_arm64 ;;
  Darwin/x86_64) platform=darwin_amd64 ;;
  *) echo "pgairlock: unsupported runner platform $(uname -s)/$(uname -m)" >&2; exit 1 ;;
esac

base="${PGAIRLOCK_RELEASE_BASE_URL:-https://github.com/pgairlock/pgairlock/releases/download}"
archive="pgairlock_${version#v}_${platform}.tar.gz"
dir="${PGAIRLOCK_WORK_DIR:-$(mktemp -d)}/bin"
mkdir -p "$dir"

curl -fsSL --retry 3 -o "$dir/$archive" "$base/$version/$archive"
curl -fsSL --retry 3 -o "$dir/checksums.txt" "$base/$version/checksums.txt"

expected="$(awk -v f="$archive" '$2 == f || $2 == "*"f { print $1 }' "$dir/checksums.txt")"
if [[ ! "$expected" =~ ^[0-9a-f]{64}$ ]]; then
  echo "pgairlock: $archive is not listed in checksums.txt" >&2
  exit 1
fi
if command -v sha256sum > /dev/null; then
  actual="$(sha256sum "$dir/$archive" | awk '{print $1}')"
else
  actual="$(shasum -a 256 "$dir/$archive" | awk '{print $1}')"
fi
if [[ "$actual" != "$expected" ]]; then
  echo "pgairlock: checksum mismatch for $archive (expected $expected, got $actual)" >&2
  exit 1
fi

tar -xzf "$dir/$archive" -C "$dir" pgairlock
chmod +x "$dir/pgairlock"
echo "$dir/pgairlock"
