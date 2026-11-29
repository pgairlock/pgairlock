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
