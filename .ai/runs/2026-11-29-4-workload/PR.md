## What and why
Part of #4 (T4.1): declare a synthetic workload and load it with strict validation and a canonical SHA-256. Manifest recording and rehearsal integration remain a later step.

Spec: `.ai/specs/2026-11-28-rehearsal.md` (Workload section)

## Change type
- [x] new: introduces a workload loader

## Evidence card
| Field | Value |
|---|---|
| Requirement / acceptance criterion | Valid workload loads; unknown keys, invalid ranges and weights fail; SHA stable across YAML formatting |
| Environment (PG version, fixture, seed) | Unit tests only; inline YAML, seed 0; shipped workload seed 42 |
| How it was checked (test names, commands) | TestLoadValid, TestLoadInvalid, TestShaCanonical, TestMixWeightsAndIdentity, TestLabWorkload; gofmt, go build ./..., go vet ./..., go test ./... |
| Expected | Strict rejection and stable SHA; all checks pass |
| Actual | See PLAN.md validation results |
| RED before GREEN (test failed on old code) | yes: undefined Config and Load |
| What this does NOT prove | SQL correctness, workload replay, throughput, or manifest wiring |

## Merge danger
An incorrect configuration or digest could weaken future reproducibility. Strict parsing and canonicalization tests cover the loader; no runtime integration is included.

## Checklist
- [x] Spec followed within the explicitly requested subset
- [x] Tests added first; validation results recorded in PLAN.md
- [x] No gate, invariant or regression fixture weakened
- [x] Existing public contracts unchanged
- [ ] Integration tests (not applicable: no database execution)
- [ ] UI screenshots (not applicable)
