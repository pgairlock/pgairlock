## What and why
Inline foreign keys made derived migrations create indexes/constraints before added columns, or create child tables before referenced keys. Split those foreign keys through the parser AST and attach them after all columns, keys and indexes. Preserve constraint names, actions and deferrability.

Spec: `.ai/specs/2026-11-28-rehearsal.md`; acceptance criteria: review cases on c3e7f5c.

## Change type
- [x] expand: extends an existing block

## Evidence card
| Field | Value |
|---|---|
| Requirement / acceptance criterion | Both inline-FK ordering regressions produce executable migrations |
| Environment (PG version, fixture, seed) | PostgreSQL 17, local lab; inline deterministic SQL, two unique scratch databases per case |
| How it was checked (test names, commands) | TestInlineForeignKeysDeferredWithoutTheirColumns; TestInlineForeignKeysApply (index, CHECK, UNIQUE, late PK, named FK options, table FK cycle); go build ./...; go vet -tags integration ./...; go test ./...; go test -tags integration ./pkg/engine/diff -count=1 |
| Expected | DDL applies; catalog matches separately applied target schema; scratch databases dropped |
| Actual | All six integration cases pass; column order/defaults/nullability, constraint names/options and indexes match |
| RED before GREEN (test failed on old code) | yes: 42703 for indexes/CHECK/UNIQUE, 42830 for late referenced keys; unit ordering assertions fail |
| What this does NOT prove | Arbitrary unsupported schema changes or production data compatibility; catalog comparison covers the objects used by these cases |

## Merge danger
Incorrect extraction could lose FK options or duplicate named constraints. The integration cases compare realized catalog definitions and names. Existing diff tests cover lifecycle, rekeying and unknown differences.

## Checklist
- [x] Spec followed; task-specific acceptance criteria recorded in PLAN.md
- [x] Tests added first; go test ./... and diff integration tests pass locally
- [x] No gate, invariant or regression fixture weakened
- [x] Public contract unchanged
- [x] No UI change
