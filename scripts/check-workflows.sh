#!/usr/bin/env bash
# Parse workflows and documented YAML examples using the existing Go YAML dependency.
# Optional root is useful for checking a temporary fixture tree without editing workflows.
set -euo pipefail
root="$(cd "$(dirname "$0")/.." && pwd)"
PGAIRLOCK_WORKFLOW_ROOT="$(cd "${1:-$root}" && pwd)"
export PGAIRLOCK_WORKFLOW_ROOT
cd "$root"
go test ./action/test -run '^TestWorkflow' -count=1
