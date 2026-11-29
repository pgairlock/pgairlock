## What and why
Product CLI flag errors now honor the existing --json option even when Cobra stops parsing before it. Explicit false values, the -- delimiter and string flag values retain their meaning. Closes #32.

Spec: `.ai/specs/issue-map.md` (E07-S01), with the maintainer's product-only scope. T32.1 strict schema/refusal checks and T32.3 closed-port coverage already existed and were verified.

## Change type
- [x] expand: extends an existing block

## Evidence card
| Field | Value |
|---|---|
| Requirement / acceptance criterion | Product usage errors produce one schema-valid JSON envelope, exit 2, usage code and next_action |
| Environment (PG version, fixture, seed) | No running database; existing SQL fixtures and an ephemeral closed localhost port |
| How it was checked (test names, commands) | TestProductFlagErrorsHonorJSONAfterError, TestUsageJSONOptOutAndBoundaries, existing product tests; go build ./..., go vet ./..., go test ./... |
| Expected | JSON errors regardless of flag order; non-product commands reject --json; closed lab port exits 5 with environment code |
| Actual | All checks passed, including private-reference, hook and AGENTS gates |
| RED before GREEN (test failed on old code) | yes: flag-order tests failed before the implementation |
| What this does NOT prove | Live Postgres rehearsal or integration behavior |

## Merge danger
Incorrect output-mode detection could send text to JSON consumers or mistake a string value for an option. Regression cases cover both, including opt-out and the -- delimiter.

## Checklist
- [x] Spec followed; maintainer scope excludes new flags and non-product envelopes
- [x] Tests added first; go test ./... passed (integration tests not needed for this CLI-only change)
- [x] No gate, invariant or regression fixture weakened
- [x] Public contract unchanged
- [ ] UI change: screenshots attached (not applicable)
