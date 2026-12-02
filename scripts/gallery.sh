#!/usr/bin/env bash
# Failure-gallery docs (spec .ai/specs/2026-12-01-failure-gallery.md, "Docs page").
#   scripts/gallery.sh regen [-case <id>] [-machine "<lab host>"]
#       On the local lab: rehearse each reproducible case's incident and fixed
#       migrations once, write docs/gallery/<case>/proofs/{incident,fixed}.{json,md}
#       and provenance.json, then regenerate the site pages.
#       DSN: $PGAIRLOCK_TEST_DSN, else the local lab (loopback only).
#   scripts/gallery.sh pages
#       Regenerate docs/site/src/content/docs/gallery/ from the committed files (no database).
#   scripts/gallery.sh check
#       Validate the cases and run the freshness and provenance tests.
set -euo pipefail
cd "$(git rev-parse --show-toplevel)"
cmd="${1:-}"
[[ $# -gt 0 ]] && shift
case "$cmd" in
  regen|pages) exec go run ./lab/cmd/gallery "$cmd" "$@" ;;
  check) go run ./lab/cmd/gallery && exec go test ./lab/cmd/gallery -run 'TestGallery(PagesFresh|ProofProvenance|Page_)' ;;
  *) echo "usage: scripts/gallery.sh regen [-case <id>] [-machine <desc>] | pages | check" >&2; exit 2 ;;
esac
