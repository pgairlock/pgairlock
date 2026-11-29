# Project creation and budget validation: plan
Issue: #11, #9   Spec: .ai/specs/2026-11-28-authz.md, .ai/specs/2026-11-28-approval.md   Branch: fix/11-9-input-validation

## Agreement (before any code)
- Goal / who benefits: developers receive actionable project-name errors; DBAs can only store valid positive lock budgets.
- Scope: T11.1 and T9.1 as requested: positive budgets, supported invariant keys with schema/table, developer create/list HTTP coverage, empty/duplicate name field errors.
- Out of scope: project update/delete, authorization or approval changes, dependencies.
- Success criteria: 0/-1 and malformed keys return 422; 1 ms succeeds for both budget kinds; project creation appears in the team's list; empty/duplicate names return 422 invalid_input with a name field error.
- Sources of truth: user task lines, authorization and approval specs, shared envelope and OpenAPI.
- Proof that will be captured: failing HTTP tests before implementation; passing targeted integration tests; build, vet, unit tests and repository gates.

## Phases
- [x] 1. failing tests (RED)
- [x] 2. implementation (GREEN)
- [x] 3. refactor, docs

## Progress
- Plan recorded before code changes.
- RED: targeted integration tests failed on the original implementation: zero and malformed budget keys returned 200; duplicate project name returned 409; empty and whitespace names lacked field errors. Negative budgets and valid values already passed.
- GREEN: both new HTTP tests passed on the local lab (0.729s); complete API integration suite passed (10.685s).
- Verification: go build ./..., go vet ./..., go test ./... all passed. Private-reference, hook and agent-guidance gates passed; git diff --check passed.
- No push or PR requested; one local commit contains both tasks.

## Decisions / open questions
- Requested field errors require an optional `error.fields` map in the shared envelope and its schemas. This is part of the explicitly requested validation contract.
- Project insertion currently lives in entities.go; map its specific unique constraint there using a helper in crud.go.

## Friction log
- HTTP tests use the local Postgres lab and require sandbox access to localhost.
