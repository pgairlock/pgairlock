#!/usr/bin/env bash
# Installs locally built packages the way a user would and checks, per channel, that `pgairlock version` is right
# and that the installed binary is byte-identical to the one in the release archive. Nothing is published.
# Usage: smoke.sh DIST PACKAGES VERSION CHANNEL...   (channels: npm, pip, brew)
#   DIST      release archives and checksums.txt
#   PACKAGES  output of `go run ./packaging`
set -euo pipefail
here="$(cd "$(dirname "$0")" && pwd)"
dist="$(cd "$1" && pwd)" packages="$(cd "$2" && pwd)" version="$3"
shift 3

case "$(uname -s)/$(uname -m)" in
  Linux/x86_64) platform=linux_amd64 ;;
  Linux/aarch64 | Linux/arm64) platform=linux_arm64 ;;
  Darwin/arm64) platform=darwin_arm64 ;;
  Darwin/x86_64) platform=darwin_amd64 ;;
  *) echo "unsupported platform" >&2; exit 1 ;;
esac

tmp="$(mktemp -d)"
registry_pid="" brew_tap=""
cleanup() {
  if [[ -n "$registry_pid" ]]; then
    kill "$registry_pid" 2>/dev/null || true
    wait "$registry_pid" 2>/dev/null || true
  fi
  if [[ -n "$brew_tap" ]]; then
    brew uninstall --force "$brew_tap/pgairlock" >/dev/null 2>&1 || true
    brew untap --force "$brew_tap" >/dev/null 2>&1 || true
  fi
  rm -rf "$tmp"
}
trap cleanup EXIT

sha() { if command -v sha256sum >/dev/null; then sha256sum "$1"; else shasum -a 256 "$1"; fi | awk '{ print $1 }'; }
tar -xzf "$dist/pgairlock_${version}_${platform}.tar.gz" -C "$tmp" pgairlock

# check CHANNEL BINARY COMMAND...: the binary is the release binary and COMMAND reports the version.
check() {
  local channel="$1" binary="$2" got
  shift 2
  [[ "$(sha "$binary")" == "$(sha "$tmp/pgairlock")" ]] || { echo "::error::$channel: $binary is not the release binary" >&2; exit 1; }
  got="$("$@" version)"
  [[ "$got" == "pgairlock $version" ]] || { echo "::error::$channel reports '$got', want 'pgairlock $version'" >&2; exit 1; }
  echo "ok   $channel: $got, byte-identical to the release binary"
}

smoke_npm() {
  local main want=0 got=0
  main="$(basename "$(find "$packages/npm" -name '*.tgz' | grep -Ev -- '-(darwin|linux)-(x64|arm64)\.tgz$')" .tgz)"
  mkdir "$tmp/npm"
  node "$here/test-registry.mjs" > "$tmp/registry-url" &
  registry_pid=$!
  for _ in {1..50}; do [[ -s "$tmp/registry-url" ]] && break; sleep 0.1; done
  NPM_CONFIG_REGISTRY="$(cat "$tmp/registry-url")"
  [[ "$NPM_CONFIG_REGISTRY" == http://127.0.0.1:* ]] || { echo "::error::the test registry did not start" >&2; exit 1; }
  # The only credentials npm can see are fake and for the local registry.
  echo "${NPM_CONFIG_REGISTRY#http:}/:_authToken=local-test" > "$tmp/npmrc"
  export NPM_CONFIG_REGISTRY NPM_CONFIG_USERCONFIG="$tmp/npmrc" NPM_CONFIG_CACHE="$tmp/npm-cache" NPM_CONFIG_PROVENANCE=false

  bash "$here/publish-npm.sh" "$packages/npm" > "$tmp/publish.log" 2>&1 || { cat "$tmp/publish.log"; exit 1; }
  bash "$here/publish-npm.sh" "$packages/npm" > "$tmp/again.log" 2>&1 || { cat "$tmp/again.log"; exit 1; }
  [[ "$(grep -c '^published ' "$tmp/publish.log")" == 5 && "$(grep -c '^skip ' "$tmp/again.log")" == 5 ]] \
    || { echo "::error::npm: want 5 packages published once and skipped on a re-run" >&2; cat "$tmp/publish.log" "$tmp/again.log"; exit 1; }

  cd "$tmp/npm"
  npm install --silent --no-audit --no-fund --prefix . "pgairlock@${main#pgairlock-}"
  check npm "$(echo node_modules/pgairlock-*/bin/pgairlock)" npx --yes "pgairlock@${main#pgairlock-}"
  # The exit code is the verdict: the launcher must not change it.
  "$tmp/pgairlock" no-such-command >/dev/null 2>&1 || want=$?
  node_modules/.bin/pgairlock no-such-command >/dev/null 2>&1 || got=$?
  [[ "$want" != 0 && "$got" == "$want" ]] || { echo "::error::npm: exit code $got, want $want" >&2; exit 1; }
  cd - >/dev/null
}

smoke_pip() {
  python3 -m venv "$tmp/venv"
  # --pre: snapshot versions are development releases.
  "$tmp/venv/bin/pip" install --quiet --disable-pip-version-check --no-index --pre --find-links "$packages/pypi" pgairlock
  check pip "$tmp/venv/bin/pgairlock" "$tmp/venv/bin/pgairlock"
}

smoke_brew() {
  export HOMEBREW_NO_AUTO_UPDATE=1 HOMEBREW_NO_INSTALL_CLEANUP=1 HOMEBREW_NO_ENV_HINTS=1
  if brew list --formula pgairlock >/dev/null 2>&1; then
    echo "::error::brew: pgairlock is already installed; this test would replace it" >&2
    exit 1
  fi
  brew_tap=pgairlock/smoke
  brew tap-new --no-git "$brew_tap" >/dev/null
  bash "$here/homebrew-tap/render-formula.sh" "v$version" "$dist/checksums.txt" "file://$dist" \
    > "$(brew --repository "$brew_tap")/Formula/pgairlock.rb"
  brew install --quiet "$brew_tap/pgairlock"
  brew test "$brew_tap/pgairlock"
  check brew "$(brew --prefix "$brew_tap/pgairlock")/bin/pgairlock" "$(brew --prefix)/bin/pgairlock"
}

for channel in "$@"; do
  case "$channel" in
    npm | pip | brew) "smoke_$channel" ;;
    *) echo "unknown channel $channel" >&2; exit 2 ;;
  esac
done
