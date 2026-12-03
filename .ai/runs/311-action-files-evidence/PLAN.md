# Action files evidence: plan
Issue: #311   Spec: .ai/specs/2026-12-01-migration-sources.md   Branch: fix/action-files-evidence

## Agreement (before any code)
- Goal / who benefits: Action users receive a lint failure when a valid proof is green but lint reports errors.
- Scope: files-mode expected exit calculation and Action regression tests.
- Out of scope: CLI contracts, source-mode behavior, dependencies, protected fixtures, commits and publishing.
- Success criteria (checkable): green/amber proofs plus lint errors retain verdict and artifacts with exit 1; warnings do not override the verdict; contradictory exits remain exit 5 without published evidence.
- Sources of truth: issue #311 (no comments), CLI proveFiles exit calculation, source-mode lint handling, migration-sources spec.
- Proof that will be captured: new tests failing before implementation, passing Action tests, shellcheck, Go Action tests and repository checks required by the brief.

## Phases
- [x] 1. failing tests (RED)
- [x] 2. implementation (GREEN)
- [x] 3. review and verification

## Progress
- Read brief, repository instructions, relevant spec and CLI behavior; issue scope agrees with the requested fix.
- RED: `bash action/test/run-tests.sh` exited 1 with 22 failed assertions on the unchanged implementation, including green/amber lint errors and contradictory exits 0/3 with lint errors.
- GREEN: the same Action suite passed after the fix; `go test ./action/...` passed with `GOCACHE=/tmp/pgairlock-311-go-cache`.
- Build, vet, docsgen check (37 pages), private-reference gate, hook tests, agent-instruction checks, Bash syntax and diff whitespace checks passed.
- ShellCheck could not run: executable absent; Docker fallback unavailable (socket access denied). Bash 3.2 skips existing globstar tests; all new files-mode tests ran.
- Full Go suite was run and failed outside the Action package; failure details are recorded in the handoff.
- No protected fixtures or goldens changed; no commits or pushes.

## Decisions / open questions
- Use generated SARIF lint error results to calculate the files-mode expected exit; preserve proof validation and source-mode behavior.

## Friction log
- Shell GitHub access failed; issue and comments were read through the GitHub connector.
