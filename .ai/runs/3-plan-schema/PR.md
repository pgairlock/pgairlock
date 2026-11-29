## What and why
Add the missing schema for the data in `pgairlock plan --json`, register it for embedded validation, and exercise real CLI output and malformed documents. Closes #3 (T3.2).

Spec: `.ai/specs/2026-11-28-rehearsal.md` (operation classification); task-authorized public schema addition.

## Change type
- [x] new: introduces a new block or contract

## Evidence card
| Field | Value |
|---|---|
| Requirement / acceptance criterion | Plan data validates; malformed data is rejected |
| Environment (PG version, fixture, seed) | No database; action red/green, demo V7/V8 SQL; synthetic edge cases |
| How it was checked (test names, commands) | TestPlanOutputSchema, TestPlanContractRejectsMalformedData, schema example tests; gofmt, go build ./..., go vet ./..., go test ./...; private/hook/agent checks |
| Expected | Eight schemas compile; valid output passes and invalid fields fail |
| Actual | All targeted tests, build, vet, full unit suite and repository checks pass |
| RED before GREEN (test failed on old code) | yes: seven schemas instead of eight and unknown schema plan.v1.json |
| What this does NOT prove | Actual database locks, reversibility, or completeness of unknown reasons |

## Merge danger
A schema mismatch could reject CLI output. Tests validate actual CLI data, including empty arrays, compound operations and unknown statements. This preserves current output: OneWay and per-statement reasons are not serialized by the CLI. The console reads proof statements, so no web schema sync is needed.

## Checklist
- [x] Spec followed; deviations listed above
- [x] Tests added first; go test ./... passes
- [x] No gate, invariant or regression fixture weakened
- [x] Public schema addition authorized by maintainer and documented
- [ ] Integration tests (not run; no database behavior changed)
