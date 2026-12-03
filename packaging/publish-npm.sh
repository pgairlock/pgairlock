#!/usr/bin/env bash
# Publishes the npm packages in DIR. A version that is already on the registry is skipped, so a re-run
# finishes an interrupted publish. The main package goes last: it must never point at missing binaries.
# Usage: publish-npm.sh DIR   (NPM_CONFIG_REGISTRY overrides the registry; scripts use it for local tests)
set -euo pipefail
dir="$(cd "$1" && pwd)"
registry="${NPM_CONFIG_REGISTRY:-https://registry.npmjs.org}"
registry="${registry%/}"

# registry_get VERSION_OR_TAG: prints the version, or nothing when the registry has none. Fails on any other answer.
registry_get() {
  local body code
  body="$(mktemp)"
  code="$(curl -sS --retry 3 -o "$body" -w '%{http_code}' "$registry/pgairlock/$1")"
  case "$code" in
    200) jq -r .version "$body" ;;
    404) ;;
    *) echo "publish-npm: $registry answered $code for pgairlock@$1" >&2; return 1 ;;
  esac
}

publish() { # VERSION DIST_TAG
  local found
  found="$(registry_get "$1")"
  if [[ -n "$found" ]]; then
    echo "skip pgairlock@$1: already published"
    return
  fi
  npm publish "$dir/pgairlock-$1.tgz" --access public --tag "$2"
  echo "published pgairlock@$1 ($2)"
}

main=""
for tgz in "$dir"/pgairlock-*.tgz; do
  version="$(basename "$tgz" .tgz)"
  version="${version#pgairlock-}"
  if [[ "$version" =~ -((darwin|linux)-(x64|arm64))$ ]]; then
    publish "$version" "${BASH_REMATCH[1]}"
  else
    main="$version"
  fi
done
[[ -n "$main" ]] || { echo "publish-npm: no main package in $dir" >&2; exit 1; }

tag=latest
if [[ "$main" == *-* ]]; then
  tag=next
else
  latest="$(registry_get latest)"
  # Publishing an older release must not move `latest` back.
  if [[ -n "$latest" && "$(printf '%s\n%s\n' "${latest%%-*}" "$main" | sort -V | tail -n 1)" != "$main" ]]; then tag=previous; fi
fi
publish "$main" "$tag"
