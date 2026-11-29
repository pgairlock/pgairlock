# Change file validation: plan
Issue: #12 (T12.2, T12.4)
Spec: .ai/specs/2026-11-28-authz.md; .ai/specs/2026-11-28-approval.md
Branch: fix/12-file-limits

## Agreement (before any code)
- Goal / who benefits: reject oversized migration files and prove agent attribution.
- Scope: 256 KiB per SQL file; missing/duplicate V validation tests; agent owner and token assertions.
- Out of scope: transaction-header changes, idempotency, structured transformations, approval/auth changes.
- Success criteria: missing V, two V files and files over 262144 bytes return 422 invalid_input; the boundary is accepted for V and U independently; agent changes identify the exact owner and token.
- Sources of truth: issue #12 tasks T12.2/T12.4; shared validFiles validator; authz token model and approval R02.
- Proof: failing database-free regression before implementation; requested build/vet/unit checks; integration compilation only (no test DSN).

## Phases
- [x] 1. failing tests (RED)
- [x] 2. implementation (GREEN)
- [x] 3. refactor, docs

## Progress
- Scope recorded before code changes.
- RED: TestValidFiles_SizeLimit failed for V/over, V/multibyte_over, U/over and U/multibyte_over: validFiles() error = <nil>; want rejection true.
- GREEN: the same test passed after adding the size guard.
- Passed: go build ./..., go vet ./..., go vet -tags integration ./..., go test ./....
- Passed: go test -tags integration -run '^$' ./... (compilation only; no integration tests run).
- Passed: scripts/check-private.sh, scripts/test-hooks.sh, scripts/check-agents.sh, git diff --check.
- Unit suite initially hit sandbox localhost-bind restrictions; rerun with permission passed.

## Decisions / open questions
- Limit measures SQL bytes, not characters or total request bytes.
- Existing request-body cap remains independent.
- Unit coverage supplements integration tests to capture RED without Postgres.

## Friction log
- Integration tests cannot run without PGAIRLOCK_TEST_DSN.
