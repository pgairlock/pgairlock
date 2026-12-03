#!/usr/bin/env bash
# Prints the Homebrew formula for a release.
# Usage: render-formula.sh vX.Y.Z checksums.txt [base-url]
set -euo pipefail
tag="$1" checksums="$2" base="${3:-https://github.com/pgairlock/pgairlock/releases/download/$1}"
[[ "$tag" =~ ^v[0-9]+\.[0-9]+\.[0-9]+(-[0-9A-Za-z.]+)?$ ]] || { echo "tag must look like v0.1.0" >&2; exit 1; }
version="${tag#v}"

# source_lines PLATFORM: the url and sha256 of one archive.
source_lines() {
  local archive="pgairlock_${version}_$1.tar.gz" sum
  sum="$(awk -v f="$archive" '$2 == f || $2 == "*"f { print $1 }' "$checksums")"
  [[ "$sum" =~ ^[0-9a-f]{64}$ ]] || { echo "$archive is not listed in $checksums" >&2; return 1; }
  printf '      url "%s/%s"\n      sha256 "%s"' "$base" "$archive" "$sum"
}
darwin_arm64="$(source_lines darwin_arm64)"
darwin_amd64="$(source_lines darwin_amd64)"
linux_arm64="$(source_lines linux_arm64)"
linux_amd64="$(source_lines linux_amd64)"

cat <<EOF
# Written by .github/workflows/update-formula.yml from the release's checksums.txt. Do not edit.
class Pgairlock < Formula
  desc "Rehearse Postgres migrations on a lab clone and produce a Change Proof"
  homepage "https://github.com/pgairlock/pgairlock"
  version "$version"
  license "Apache-2.0"

  on_macos do
    depends_on macos: :ventura

    on_arm do
$darwin_arm64
    end
    on_intel do
$darwin_amd64
    end
  end

  on_linux do
    on_arm do
$linux_arm64
    end
    on_intel do
$linux_amd64
    end
  end

  def install
    bin.install "pgairlock"
  end

  test do
    assert_equal "pgairlock #{version}", shell_output("#{bin}/pgairlock version").strip
  end
end
EOF
