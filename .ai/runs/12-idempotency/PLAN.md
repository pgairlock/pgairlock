# T12.3: create-change idempotency
Issue: #12   Spec: .ai/specs/2026-11-28-approval.md (idempotency mechanism), .ai/specs/2026-11-28-authz.md   Branch: feat/12-idempotency

## Agreement (before any code)
- Goal / who benefits: clients can safely retry change creation.
- Scope: optional Idempotency-Key on create-change, existing table, owner and concrete route scoping, saved creation snapshot, OpenAPI.
- Out of scope: decision behavior, policy/auth changes, migrations, push or PR creation.
- Success criteria: sequential and concurrent retries create one change and audit entry; changed payload conflicts with 409; other owners/routes remain independent; unkeyed requests create separately.
- Sources of truth: user-authorized T12.3 contract (409 overrides approval spec's decision-only 422).
- Proof: RED integration tests on old implementation; GREEN integration tests against local lab; build, vet, unit and repository checks.

## Phases
- [x] 1. failing tests (RED)
- [x] 2. implementation (GREEN)
- [x] 3. refactor, docs

## Decisions / open questions
- Reuse the existing primary-key insert/wait transaction mechanism; no migration.
- Owner means user ID, including a token's owner. Authorization runs before replay.
- The complete response body is stable: keyed responses retain the creation request ID with duration zero.

## Progress
- Scope recorded before tests and implementation.
- RED: sequential replay produced IDs 1 and 2; eight concurrent requests produced eight changes on the original code.

## Friction log

- Test commit: 82eb6f6.
- GREEN: API and store integration suites passed with `-race -tags integration -count=1` against the local lab (API 46.748s; store 10.164s).
- Passed: gofmt, `go build ./...`, `go vet ./...`, `go test ./...`, OpenAPI drift test, private-reference gate, hook tests, AGENTS checks, `git diff --check`.
- No migration, protected oracle changes, policy/auth edits, dependencies, or push.
- Sandbox friction: Go cache relocated to /tmp; local database/listener tests and Git metadata writes needed sandbox escalation. Re-runs passed.
