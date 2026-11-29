## What and why
Add rehearsal integration coverage for T17.4, T22.2 and T22.3 (#17, #22): clone creation timing must be positive and identify the trial clone; old queries must report named RENAME and NOT NULL breaks. A constant-default control stays compatible. Update A-AC7 with the maintainer's inconclusive allowance and a reproducible successful-migration / broken-INSERT case.

Spec: `.ai/specs/2026-11-28-attacks-core.md`, `.ai/specs/2026-11-28-rehearsal.md`

## Change type
- [x] reuse: uses existing building blocks only
- [ ] combine: wires existing blocks in a new way
- [ ] expand: extends an existing block
- [ ] new: introduces a new block or contract

## Evidence card
| Field | Value |
|---|---|
| Requirement / acceptance criterion | T17.4, A-AC6, A-AC7 |
| Environment (PG version, fixture, seed) | Local lab; server version not separately recorded; golden.TestOptions, 5,000 customers / 100,000 interactions, seed 42 |
| How it was checked (test names, commands) | TestRehearse_CloneCreatedObservation, TestATK001_RenameNamedBreak, TestATK001_NotNullInsert; go test -tags integration ./pkg/engine/rehearse -run 'TestATK001_\|TestRehearse_CloneCreatedObservation' -count=1 -v |
| Expected | Positive timing for each trial clone; q001 broke/42703; q003 broke/23502 without default and held with default |
| Actual | All expected results reproduced; both trials complete their migration |
| RED before GREEN (test failed on old code) | n.a.: existing implementation passes; Go overlay forcing broke → held fails both negative cases; overlay removing clone_created_ms fails timing test; normal implementation passes again |
| What this does NOT prove | Production workloads, other application queries, attack role isolation or performance budgets |

## Merge danger
Test/spec additions only; no runtime behavior changed. Protected atk001/doc.md and the existing rehearsal integration test file remain untouched. NOT NULL tests explicitly use SET NOT NULL to schedule ATK-001, since ADD COLUMN DEFAULT alone does not require that attack.

## Checklist
- [x] Spec followed; deviations listed above
- [x] Tests added first; go test ./... and integration tests pass locally
- [x] No gate, invariant or regression fixture weakened
- [x] Public contract unchanged
- [ ] UI change: screenshots attached (not applicable)
