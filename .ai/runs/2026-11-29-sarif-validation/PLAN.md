# SARIF validation and label: plan
Issues: #15 (T15.3), #21 (T21.3)   Branch: fix/15-sarif
Spec: .ai/specs/issue-map.md; .ai/specs/2026-11-28-injection-containment.md (rendering boundary)

## Agreement (before any code)
- Goal / who benefits: SARIF consumers get schema-valid lint output and the evidence label on every proof run.
- Scope: validate CLI lint SARIF against the vendored 2.1.0 schema; check every rule's HTTPS help URI; add run.properties.label and assert it for red, amber and green; update affected goldens.
- Out of scope: all other tasks in issues #15 and #21, UI, public schemas, dependencies, policy, attack oracles.
- Success criteria (checkable): CLI validation and help links pass; all three proof runs carry proof.Label and validate against SARIF 2.1.0.
- Sources of truth: supplied T15.3/T21.3 gap analyses; vendored SARIF schema; proof.Label; existing rendering tests.
- Proof that will be captured: failing label test on old code, focused GREEN, build, both vet variants, full unit suite, integration compilation only.

## Phases
- [x] 1. failing tests (RED)
- [x] 2. implementation (GREEN)
- [x] 3. review and validation

## Progress
- Scope recorded before code changes.
- RED: TestSARIFGoldenAndSchema failed for red, amber and green: run.properties.label was empty. TestLintSARIF passed with the added coverage.
- GREEN: focused tests passed and four affected goldens were updated.
- Build, standard vet, integration-tag vet and integration compile-only passed.
- Full unit suite passed after rerunning with localhost listener permission; the sandbox-only run failed on denied bind operations.
- Private-reference, hook and agent-guidance checks passed; diff reviewed, protected files unchanged.

## Decisions / open questions
- Use the shared SARIF run property bag for the fixed evidence label.
- No dedicated lint/render spec exists in .ai/specs; supplied task definitions govern scope.
- Integration tests will not run: PGAIRLOCK_TEST_DSN is unavailable.

## Friction log
- None.
