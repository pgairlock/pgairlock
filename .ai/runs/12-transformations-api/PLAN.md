# T12.5: declared transformations
Issue: #12   Spec: .ai/specs/2026-11-28-rehearsal.md   Branch: feat/12-transformations-api

## Agreement (before any code)
- Goal: carry declared transformations from REST change requests into rehearsal manifests.
- Scope: create, draft PATCH, reads, persistence, idempotency, adapter mapping, OpenAPI.
- Out of scope: rehearsal internals, protected oracles, CLI flags, approval/auth policy changes.
- Success criteria: round-trip declarations; invalid declarations return 422 field errors; adapter receives declarations; manifest uses stored declarations.
- Sources of truth: rehearsal, approval and authz specs; existing proof validator and schemas; maintainer-approved REST addition in task.
- Proof: failing regression tests then passing unit/integration tests; requested build/vet checks.

## Phases
- [x] 1. failing tests (RED)
- [x] 2. implementation (GREEN)
- [x] 3. refactor, docs

## Decisions / open questions
- PATCH uses existing draft-only restrictions. Absent leaves declarations unchanged; [] clears them.
- Reuse all supported declarations from proof.ValidateTransformations, including its existing column_dropped handling.

## Progress
- RED: API round-trip failed with 422 unexpected property on the original implementation.
- RED: adapter test failed because options had no declarations before mapping was added.
- GREEN: API create/read/list/replay/PATCH/clear and 422 field-error tests; adapter mapping; store manifest binding and post-proof edit refusal.
- Verified: gofmt; go build ./...; go vet -tags integration ./...; go test ./...; API/store integration suites on the local lab; private, hook and agent gates.
- Migration 00009 follows highest 00008 on freshly fetched origin/main.

## Friction log
