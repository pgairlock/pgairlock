## What and why
T15.3 validates CLI lint SARIF against the vendored schema and checks every rule's HTTPS help URI. T21.3 adds the evidence label to the shared SARIF run, including proofs with no results, and asserts it for red, amber and green. The CLI embedded-SARIF golden changes with the shared renderer.

Refs #15
Refs #21

Spec: supplied gap tasks; .ai/specs/issue-map.md; .ai/specs/2026-11-28-injection-containment.md (rendering boundary).

## Change type
- [x] expand: extends an existing block

## Evidence card
| Field | Value |
|---|---|
| Requirement / acceptance criterion | T15.3 schema validation and HTTPS helpUri; T21.3 run label |
| Environment (PG version, fixture, seed) | Go unit tests, vendored SARIF 2.1.0 schema, red/amber/green example proofs; no database |
| How it was checked | TestLintSARIF, TestSARIFGoldenAndSchema, TestProveRendersExampleProofsWithVerdictExitCodes; build, vet, integration vet, full unit suite, integration compile-only |
| Expected | CLI SARIF validates; every rule links to HTTPS; all proof runs carry proof.Label |
| Actual | Focused tests pass; all three proof label assertions failed before implementation |
| RED before GREEN | yes: red, amber and green had an empty run.properties.label |
| What this does NOT prove | Database integration, other gap tasks, cross-surface parity |

## Merge danger
Consumers now see a fixed run property. Schema validation and updated golden tests cover serialization; verdict and finding logic are unchanged.

## Checklist
- [x] Scope follows T15.3/T21.3; affected CLI golden also updated
- [x] Tests added first
- [x] No gate, invariant or regression fixture weakened
- [x] Requested additive SARIF label only; no schema, API or flag changes
- [ ] Integration tests run locally (not run: PGAIRLOCK_TEST_DSN unavailable)
