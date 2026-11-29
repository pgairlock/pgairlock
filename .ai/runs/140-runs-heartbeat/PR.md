## What and why
Long rehearsals stopped counting toward their token's concurrency limit after 30 minutes. Renew the run row every 10 seconds and count unfinished runs whose latest heartbeat is less than 30 seconds old. Abandoned runs release their slot after that window. Closes #140.

Spec: `.ai/specs/2026-11-28-authz.md` (issue #140 supplies the run-liveness requirement).

## Change type
- [x] expand: extends an existing block

## Evidence card
| Field | Value |
|---|---|
| Requirement / acceptance criterion | Live rehearsals count beyond 30 minutes; abandoned runs release after 30 seconds |
| Environment (PG version, fixture, seed) | Local lab 127.0.0.1:55432; random isolated storetest database; fake engine and clock, no seed |
| How it was checked | TestRun_WithoutHeartbeatReleasesSlot; TestRehearse_HeartbeatKeepsLongRunCounting; app/store integration suite with race detector; build, integration vet, unit suite |
| Expected | Fresh initial heartbeat holds at 29 seconds, stale releases at 30; heartbeat-renewed run still holds at 31 minutes |
| Actual | See PLAN.md validation results |
| RED before GREEN | Stale-run test failed on old code; both regressions failed with the original age predicate restored |
| What this does NOT prove | Actual 31-minute wall-clock execution, process suspension fencing, cross-host clock synchronization |

## Merge danger
Migration 00010 must precede starting the updated server. Older workers do not heartbeat; drain them during rollout. Heartbeat database errors cancel the rehearsal, and failed finish writes rely on stale expiry. The legacy policy constant remains untouched; the store now uses heartbeat freshness.

## Checklist
- [x] Scope follows issue #140; no approval or authorization changes
- [x] Tests added before implementation
- [x] No gate, invariant or regression fixture weakened
- [x] Public contract unchanged
- [x] No UI changes
