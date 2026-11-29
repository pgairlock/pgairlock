# Server-derived transaction mode: plan
Issue: #12 (T12.1)   Spec: .ai/specs/2026-11-28-rehearsal.md   Branch: fix/12-server-transactional

## Agreement (before any code)
- Goal / who benefits: migration authors and reviewers see the execution mode declared by the file.
- Scope: derive transaction mode from the first line for V and U files on create and replacement; reject contradictory client flags with 422 invalid_input; document the existing required API field.
- Out of scope: other #12 tasks, storage migrations, approval rules, execution changes.
- Success criteria: header means false, plain SQL means true, either contradiction is rejected before storage; later-line markers have no effect.
- Sources of truth: task T12.1, rehearsal spec migration execution, parser header semantics.
- Proof that will be captured: failing unit regression output before implementation, passing build/vet/unit tests; integration coverage added but not run (no DSN).

## Phases
- [x] 1. failing tests (RED)
- [x] 2. implementation (GREEN)
- [x] 3. refactor, docs

## Progress
- Scope agreed by the explicit T12.1 request, including API rejection semantics.

- RED: six contradictory V/U cases failed before implementation (accepted instead of invalid_input); output captured in the commit message.
- GREEN: focused regression and OpenAPI drift test passed; go build ./..., go vet ./..., go test ./... passed.
- Private-reference, hook, AGENTS.md and whitespace checks passed. Integration tests were not run.

## Decisions / open questions
- Keep transactional required for compatibility; it is an assertion of the file header, not an execution-mode override.
- Apply validation to both create and edit through their shared validator.

## Friction log
- Database-backed API tests cannot run without the integration DSN.
- Used a temporary build cache; full unit suite required an approved sandbox retry for loopback HTTP listeners.

## Maintainer revision: ignore client flag (PR #118)
- Goal / scope: preserve existing clients; derive and store V/U transaction mode on create and replacement using a shared parse helper.
- Out of scope: schema requiredness, generated web types, dependencies, approval policy.
- Success criteria: header → false, plain SQL → true, mismatches accepted and derived values returned/stored; leading UTF-8 BOM stripped for parsing and header detection.
- Sources of truth: maintainer request supersedes the rejection decision above; rehearsal spec migration execution.
- Proof: RED unit regressions on old code, GREEN focused tests, build/vet/full unit suite; API integration regression for create/replacement.
- [x] RED tests
- [x] GREEN implementation and documentation
- [x] Validation; one new commit prepared, no push
- RED: old code failed 10 V/U cases (mismatches and BOM) and ParseFile BOM SQL parsing.
- GREEN: focused app/parser/OpenAPI tests passed; go build ./..., go vet ./..., go test ./... passed. Full suite needed an approved retry for local HTTP listeners.
- API integration regression compiled but skipped: PGAIRLOCK_TEST_DSN unset.
- Private-reference, hook, AGENTS.md and whitespace gates passed.
