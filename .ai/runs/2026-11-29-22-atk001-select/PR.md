## What and why
Consolidate ATK-001 selection coverage in the requested attack_test.go and extend the no-clone check to customers_archive. Existing tests cover empty/unrelated catalogs, no touched tables, selection order and deduplication, and customers versus customer_interactions. Refs #22 (T22.1).

Spec: `.ai/specs/2026-11-28-attacks-core.md`

## Change type
- [x] reuse: uses existing building blocks only

## Evidence card
| Field | Value |
|---|---|
| Requirement / acceptance criterion | T22.1: no matching v1 query is inconclusive without cloning; relation-name boundaries |
| Environment (PG version, fixture, seed) | Go unit tests; no database or fixtures required |
| How it was checked (test names, commands) | TestReferences, TestSelectQueries, TestRunNoMatchingQueries; gofmt; go build ./...; go vet ./...; go test ./... |
| Expected | Inconclusive, no NewClone call, no evidence, empty query_ids when nothing matches |
| Actual | See PLAN.md validation results |
| RED before GREEN (test failed on old code) | n.a.: existing behavior already passes; three temporary Go overlays prove failures for held status, removed early return, and substring matching |
| What this does NOT prove | Database execution, migration compatibility, or SQL parser correctness |

## Merge danger
Test-only change; no production code or public contracts changed. Full unit suite checks the renamed tests compile and run.

## Checklist
- [x] Spec followed; existing coverage relocated rather than duplicated
- [x] Tests verified against deliberately broken implementations before final validation
- [x] No gate, invariant or regression fixture weakened
- [x] Public contract unchanged
- Integration and UI checks: not applicable to this database-free test task
