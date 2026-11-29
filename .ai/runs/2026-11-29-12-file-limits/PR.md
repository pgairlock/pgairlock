## What and why
Refs #12 (T12.2, T12.4). Reject SQL files larger than 256 KiB through the existing invalid_input envelope. Add missing/duplicate V validation and exact agent owner/token attribution coverage.

Spec: .ai/specs/2026-11-28-authz.md; .ai/specs/2026-11-28-approval.md

## Change type
- [x] expand: extends an existing block

## Evidence card
| Field | Value |
|---|---|
| Requirement / acceptance criterion | T12.2 and T12.4 only |
| Environment (PG version, fixture, seed) | Local Go; no Postgres DSN |
| How it was checked | TestValidFiles_SizeLimit; API TestChange_FileValidation and TestChange_AgentAttribution compile-checked |
| Expected | Oversized V/U refused; exact boundary accepted per file; 422 invalid_input for missing/duplicate V; exact agent owner/token |
| Actual | Unit regression failed on old code and passed after the size guard; API execution awaits integration environment |
| RED before GREEN | yes: four oversized cases returned nil instead of an error |
| What this does NOT prove | HTTP/database behavior at runtime; integration tests were not run |

## Merge danger
Incorrect byte boundaries could reject valid migrations or admit oversized ones. Unit tests cover V/U boundaries, multibyte overflow and independent per-file limits. The existing request-body cap remains separate.

## Checklist
- [x] Scope follows T12.2/T12.4; no approval/auth changes
- [x] Tests added first
- [ ] Integration tests pass locally (not run: no PGAIRLOCK_TEST_DSN)
- [x] No gate, invariant or regression fixture weakened
- [x] Requested validation limit is the only behavior change

Validation: build, both vet modes, full unit suite, integration compilation, private-check, hook tests and agent checks passed. Unit tests required permission for localhost test listeners.
