# ATK-001 selection: plan
Issue: #22 (T22.1)   Spec: .ai/specs/2026-11-28-attacks-core.md   Branch: test/22-atk001-select

## Agreement (before any code)
- Goal / who benefits: maintainers can verify selection and inconclusive outcomes without a database.
- Scope: consolidate existing selection tests into attack_test.go; cover unrelated identifier suffixes in Run.
- Out of scope: production behavior, protected oracles, rehearsal integration tests, public contracts.
- Success criteria (checkable): no matching v1 query returns inconclusive and never calls NewClone; references distinguishes customers from customer_interactions and identifier prefixes/suffixes.
- Sources of truth: issue #22 T22.1 and ATK-001 materialization rules in the attack spec.
- Proof that will be captured: temporary implementation mutations fail focused tests; restored implementation passes; gofmt, build, vet and full unit suite pass.

## Phases
- [x] 1. failing tests (RED via temporary mutations; behavior already implemented)
- [x] 2. implementation (GREEN; no production change expected)
- [x] 3. refactor, docs

## Progress
- Existing select_test.go already covers the requested behavior; preserve it by renaming rather than duplicating tests.

## Decisions / open questions
- Use Go overlays for mutation checks so production and oracle files remain untouched.

## Friction log
- Task names a new file, but equivalent coverage already exists under another name.

## Validation results
- RED: all three temporary overlays failed with assertions: held status, missing early return (NewClone called), and substring matching (identifier boundary and no-clone checks).
- GREEN: unchanged production implementation passes all unit tests, including TestReferences, TestSelectQueries and TestRunNoMatchingQueries.
- gofmt applied; go build ./... and go vet ./... passed with GOCACHE in /tmp.
- go test ./... passed after rerunning with permission for loopback listeners; initial sandbox run blocked local server binds in unrelated packages.
- scripts/check-private.sh, scripts/test-hooks.sh and scripts/check-agents.sh passed.
- Protected oracle files and rehearse_integration_test.go unchanged. No database used.
