## What and why
Team members can rename projects with optimistic version checks and soft-delete projects with no live non-terminal changes. Includes transactional audit, hidden deleted resources, migration 00005, and OpenAPI updates. Existing create/list and duplicate-name handling verified. Closes #9.

Spec: `.ai/specs/2026-11-28-authz.md`

## Change type
- [x] new: introduces the requested PATCH and DELETE contracts

## Evidence card
| Field | Value |
|---|---|
| Requirement / acceptance criterion | T9.1–T9.3: CRUD, name validation, CAS, audit, visibility and agent denial |
| Environment | Local Postgres lab at 127.0.0.1:55432; isolated database per test; two-team fixtures |
| How checked | TestProject_*, TestIDOR_*, agent/developer route suites; API/store integration suites; build, vet, unit suite; repository gates |
| Expected | 422 invalid names; 409 stale rename or active changes; 404 foreign/deleted resources; 403 agent writes; audited successful mutations |
| Actual | All checks passed |
| RED before GREEN | Rename and delete HTTP tests failed with 404 before implementation; create/list already passed |
| What this does NOT prove | Production deployment or exhaustive concurrent interleavings |

## Merge danger
Apply migration 00005 before serving the new queries. Soft-deleted names remain reserved. Project locking serializes deletion with change creation and transitions; deletion visibility and status tests guard retained history.

## Checklist
- [x] Spec followed; requested contracts documented
- [x] Tests added first; unit and API/store integration tests pass
- [x] No protected oracle or gate weakened
- [x] Public contract changes listed and spec updated
- [ ] UI change: not applicable
