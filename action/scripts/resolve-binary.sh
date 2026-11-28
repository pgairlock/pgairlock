#!/usr/bin/env bash
# Resolves the pgairlock binary: INPUT_BINARY_PATH (local build) or INPUT_VERSION (release,
# verified against checksums.txt). Writes path=<binary> to $GITHUB_OUTPUT.
set -euo pipefail

out="${GITHUB_OUTPUT:-/dev/stdout}"

if [[ -n "${INPUT_BINARY_PATH:-}" ]]; then
  if [[ ! -x "$INPUT_BINARY_PATH" ]]; then
    echo "::error::binary-path '$INPUT_BINARY_PATH' is not an executable file" >&2
    exit 1
  fi
  echo "path=$INPUT_BINARY_PATH" >> "$out"
  exit 0
fi

version="${INPUT_VERSION:-}"
if [[ -z "$version" ]]; then
  echo "::error::set binary-path (local build) or version (release)" >&2
  exit 1
fi
if [[ ! "$version" =~ ^v[0-9]+\.[0-9]+\.[0-9]+(-[0-9A-Za-z.]+)?$ ]]; then
  echo "::error::version must look like v0.1.0" >&2
  exit 1
fi

case "$(uname -s)/$(uname -m)" in
  Linux/x86_64) platform=linux_amd64 ;;
  Linux/aarch64 | Linux/arm64) platform=linux_arm64 ;;
  Darwin/arm64) platform=darwin_arm64 ;;
  Darwin/x86_64) platform=darwin_amd64 ;;
  *) echo "::error::unsupported runner platform $(uname -s)/$(uname -m)" >&2; exit 1 ;;
esac

base="${PGAIRLOCK_RELEASE_BASE_URL:-https://github.com/pgairlock/pgairlock/releases/download}"
archive="pgairlock_${version#v}_${platform}.tar.gz"
dir="${RUNNER_TEMP:-$(mktemp -d)}/pgairlock-bin"
mkdir -p "$dir"

curl_args=(-fsSL --retry 3)
if [[ -n "${GH_TOKEN:-}" && "$base" == https://github.com/* ]]; then
  curl_args+=(-H "Authorization: Bearer $GH_TOKEN")
fi
curl "${curl_args[@]}" -o "$dir/$archive" "$base/$version/$archive"
curl "${curl_args[@]}" -o "$dir/checksums.txt" "$base/$version/checksums.txt"

expected="$(awk -v f="$archive" '$2 == f || $2 == "*"f { print $1 }' "$dir/checksums.txt")"
if [[ ! "$expected" =~ ^[0-9a-f]{64}$ ]]; then
  echo "::error::$archive is not listed in checksums.txt" >&2
  exit 1
fi
if command -v sha256sum >/dev/null; then
  actual="$(sha256sum "$dir/$archive" | awk '{print $1}')"
else
  actual="$(shasum -a 256 "$dir/$archive" | awk '{print $1}')"
fi
if [[ "$actual" != "$expected" ]]; then
  echo "::error::checksum mismatch for $archive (expected $expected, got $actual)" >&2
  exit 1
fi

tar -xzf "$dir/$archive" -C "$dir" pgairlock
chmod +x "$dir/pgairlock"
echo "path=$dir/pgairlock" >> "$out"
