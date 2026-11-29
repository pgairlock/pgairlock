## What and why
Closes #16 (T16.1) and #20 (T20.1): proofs expose a deterministic change class and per-statement one-way markers. Rename, drop column/table and type changes retain their marker even with an undo migration. Classification is informational; verdict and attack selection are unchanged.

Spec: `.ai/specs/2026-11-28-rehearsal.md`

## Change type
- [x] expand: extends an existing block (maintainer-approved proof contract extension)

## Evidence card
| Field | Value |
|---|---|
| Requirement / acceptance criterion | Classify index/add column/drop column; mark all specified one-way operations |
| Environment | Local Postgres lab, uniquely named template, golden.TestOptions seed |
| How checked | TestStatementOneWay, TestChangeClass, TestChangeClassAndOneWayAreInformational, TestRehearse_ChangeClass; build; integration-tagged vet; full unit suite; console typecheck and sync/parity tests |
| Expected | expand for index/nullable column; one_way for drops, rename and type changes; contract only with matched down recreation |
| Actual | Focused unit and all three lab cases pass; full unit suite fails only protected golden digest expectations |
| RED before GREEN | yes: missing API compile failures; rename-index and wrong-table undo behavioral failures |
| What this does NOT prove | Structural down-plan matching does not prove schema/data restoration; ATK-004 remains authoritative |

## Merge danger
The required proof fields change canonical digests. Public examples, console copies and derived OpenAPI are updated. Existing proof readers must accept the extended contract. No oracle or verdict logic changed.

Maintainer regeneration required (protected files intentionally untouched):
- `pkg/proof/render/testdata/proof-red.md`
- `pkg/proof/render/testdata/proof-amber.md`
- `pkg/proof/render/testdata/proof-green.md`
- `internal/cli/testdata/prove-amber-sarif.json`

Run `go test ./pkg/proof/render -run '^TestMarkdownGolden$' -update`, then `go test ./internal/cli -run '^TestProveRendersExampleProofsWithVerdictExitCodes$' -update`.

## Checklist
- [x] Spec followed; conservative fallback and structural matching documented
- [x] Tests added first; checks pass except the listed protected goldens
- [x] No gate, invariant or regression fixture weakened
- [x] Approved public contract change listed and spec updated
- [x] No visual UI change
