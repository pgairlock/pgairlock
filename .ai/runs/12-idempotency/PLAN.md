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
- [ ] 2. implementation (GREEN)
- [ ] 3. refactor, docs

## Decisions / open questions
- Reuse the existing primary-key insert/wait transaction mechanism; no migration.
- Owner means user ID, including a token's owner. Authorization runs before replay.
- The complete response body is stable: keyed responses retain the creation request ID with duration zero.

## Progress
- Scope recorded before tests and implementation.
- RED: sequential replay produced IDs 1 and 2; eight concurrent requests produced eight changes on the original code.

## Friction log
