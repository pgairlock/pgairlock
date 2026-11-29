# Inline foreign-key ordering: plan
Issue: review of c3e7f5c   Spec: .ai/specs/2026-11-28-rehearsal.md   Branch: fix/diff-ordering

## Agreement (before any code)
- Goal / who benefits: diff users receive executable DDL for inline foreign keys.
- Scope: split inline FKs from added columns and new tables; add them after keys and indexes.
- Out of scope: public contracts, dependencies, policy/auth, workflows, protected oracles.
- Success criteria (checkable): added-column indexes/CHECK/UNIQUE and new-table late keys apply on PostgreSQL 17 and match the target schema.
- Sources of truth: user regression cases; rehearsal spec unknown-operation requirements; parser AST.
- Proof that will be captured: failing regressions before implementation; two unique scratch databases per integration case, old schema + migration versus target schema, cleanup; build, vet with integration tag, unit and diff integration tests.

## Phases
- [x] 1. failing tests (RED)
- [x] 2. implementation (GREEN)
- [x] 3. refactor, docs

## Progress
- Scope recorded before code changes.
- RED: unit ordering assertions failed; lab rejected index/CHECK/UNIQUE with 42703 and child creation before its key with 42830.
- GREEN: six PostgreSQL 17 cases apply and match the target catalog; two unique scratch databases per case are dropped by cleanup.
- Verification passed: gofmt, go build ./..., go vet -tags integration ./..., go test ./..., diff integration suite, check-private, test-hooks, check-agents, git diff --check.
- No protected files, workflows or goldens changed; no regeneration needed.

## Decisions / open questions
- Preserve SQL options through AST deparsing in the parser adapter; no SQL string slicing.

## Friction log
- No dedicated diff spec exists; use the task's explicit acceptance criteria and rehearsal spec.

- Sandbox blocked the default Go cache and local sockets; used a temporary GOCACHE and approved local-socket test execution.
