# ATK-001 selection: plan
Issue: #22   Spec: .ai/specs/2026-11-28-attacks-core.md   Branch: test/22-atk001

## Agreement (before any code)
- Goal / who benefits: protect ATK-001 query selection and honest inconclusive results for proof consumers.
- Scope: T22.1 unit tests for references, query selection, and Run with no matching v1 query; a fake NewClone must fail if called.
- Out of scope: integration scenarios, migration-failure behavior, public contracts, dependencies, protected oracle files.
- Success criteria (checkable): customers does not match customer_interactions; only matching queries are selected, once each; no matches returns inconclusive with a clear reason before clone creation.
- Sources of truth: issue #22 T22.1, core attacks spec, attack.Env and atk001 implementation.
- Proof that will be captured: focused unit output, regression sensitivity via temporary mutations if existing code passes, go build ./..., go vet ./..., go test ./..., private-reference gate.

## Phases
- [x] 1. write tests first; capture failures or mutation RED for existing behavior
- [x] 2. fix any demonstrated bug; verify GREEN
- [x] 3. review scope and run validation

## Progress
- 2026-11-29: recorded authorized T22.1 scope before writing tests.

- 2026-11-29: new tests passed against existing code; no implementation bug found.
- 2026-11-29: mutation RED confirmed for missing reference boundaries, duplicate query selection, false held status, and missing early return (NewClone fake failed). Restored implementation byte-for-byte; focused tests GREEN.
- 2026-11-29: go build ./..., go vet ./..., go test ./... passed. Private-reference, hook, agent-guide and whitespace checks passed.

## Decisions / open questions
- Maintainer decision: migration failure on a populated lab table correctly remains inconclusive with a clear reason. No change in this task.

## Friction log
- Sandbox denied the default Go build cache and loopback listeners used by existing unit tests. Used a temporary GOCACHE; full unit suite passed after an approved run outside the sandbox.
