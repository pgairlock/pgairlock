# Action files evidence: handoff
Issue: #311   Plan: .ai/runs/311-action-files-evidence/PLAN.md   Branch: fix/action-files-evidence   PR: none
Updated: 2026-12-03; changes uncommitted.

## Goal and scope
Files-mode expected exit combines the proof verdict with active PGA lint errors in SARIF. Green/amber plus lint errors returns 1 with proof artifacts; contradictory exits remain 5. No CLI contract, source-mode behavior, dependency or protected fixture changes.

## Current state / done
- Implementation and regression tests complete; no commits or pushes.
- RED: Action suite exited 1 with 22 failed assertions on the old implementation (`/tmp/pgairlock-311-red.log`).
- GREEN: Action suite passed (`/tmp/pgairlock-311-green.log`); `go test ./action/...` passed.
- Build, vet, docsgen check, private-reference gate, hook tests, agent-instruction checks, Bash syntax and diff checks passed.
- Go checks used `GOCACHE=/tmp/pgairlock-311-go-cache` because the default cache was not writable.

## Verification limits / left
- ShellCheck is not installed; Docker socket access is denied. Run the CI ShellCheck command when available.
- Bash 3.2 skips existing globstar tests. Run Action tests on Bash 4+ for pattern coverage; all added files-mode tests ran.
- `go test ./...` fails because sandbox rules deny loopback port binding in `internal/cli`, `internal/mcp`, `lab/golden`, `pkg/llm/anthropic`, and `pkg/llm/openaicompat`. Detailed output: `/tmp/pgairlock-311-go-test.log`. Rerun in an environment permitting test listeners.
- No stale goldens and no open implementation questions.

## How to verify
```sh
bash action/test/run-tests.sh
shellcheck -x action/scripts/*.sh action/test/run-tests.sh action/test/fake-pgairlock action/test/bin/gh scripts/first-proof.sh scripts/test-first-proof.sh
go test ./action/...
```
