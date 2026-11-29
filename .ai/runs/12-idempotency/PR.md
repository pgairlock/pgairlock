## What and why
T12.3 (#12): retrying POST /projects/{id}/changes with an Idempotency-Key returns the original 201 response. A changed payload returns 409 idempotency_key_reused. Keys are scoped by owner and concrete route, including across a session and its owner's token. Creation, files, audit and saved snapshot commit atomically in the existing table; no migration.

Spec: `.ai/specs/2026-11-28-approval.md` (reused transaction mechanism), `.ai/specs/2026-11-28-authz.md`. The user-authorized create-change contract uses 409 and owner scoping; existing decision routes retain their contracts. Keyed response diagnostics retain the creation request ID and use duration zero for exact body replay.

## Change type
- [x] expand: extends an existing block

## Evidence card
| Field | Value |
|---|---|
| Requirement / acceptance criterion | Sequential and concurrent replay returns the same status/body, different body conflicts, owner/route isolation |
| Environment | Local lab 127.0.0.1:55432, fresh migrated database per API/store fixture |
| How checked | TestChange_Idempotency, TestChange_IdempotencyConcurrent, TestChange_IdempotencyConcurrentConflict; API/store integration suites with race detector; build, vet, unit suite, OpenAPI drift, repository gates |
| Expected | One creation and audit entry for concurrent identical requests; original body even after lint; 409 on changed title, intent, SQL or submitted transactional flag |
| Actual | See PLAN.md validation results |
| RED before GREEN | Yes: old implementation created a second change sequentially and eight concurrently |
| What this does NOT prove | Production throughput, cross-version replay compatibility, crash injection |

## Merge danger
A broken transaction boundary could duplicate changes. Concurrent API tests check exactly one change and create audit entry. Authorization still precedes lookup; no policy or auth files changed.

## Checklist
- [x] Spec followed; task-specific deviations listed above
- [x] Tests added first
- [x] No gate, invariant or regression fixture weakened
- [x] Public contract change authorized by T12.3 and documented in OpenAPI
- [x] Validation complete (recorded in PLAN.md)
