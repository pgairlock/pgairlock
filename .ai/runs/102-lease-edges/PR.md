## What and why
Issue #102 / #82: clone-name reuse, delayed takeover waiters, and interrupted clone creation could lose ownership guarantees or leave clones behind. Name locks serialize cooperating DDL with OID checks; takeover snapshots stale backend identities; durable creation intent makes the CREATE-before-record window recoverable. Template flags and lifecycle cleanup now follow the rehearsal protocol.

Spec: `.ai/specs/2026-11-28-rehearsal.md`, Clone section.

## Change type
- [x] expand: extends an existing block

## Evidence card
| Field | Value |
|---|---|
| Requirement / acceptance criterion | R-AC3 lease fencing, recovery and exit paths; R-AC5 template catalog flags |
| Environment (PG version, fixture, seed) | Local lab PostgreSQL 17.12; unique tiny templates and lease keys; existing rehearsal fixtures seed 42 |
| How it was checked | New drop_edges, fencing_edges, create_edges, source_edges, lifecycle_edges integration tests; required build/vet/unit/race commands |
| Expected | Serialized identity checks; successor survives delayed waiter; sweep recovers committed creation; invalid template flags refused; cleanup heartbeats, panic teardown and bounded acquisition |
| Actual | See PLAN.md final validation |
| RED before GREEN | yes: each numbered item has a demonstrated failing regression |
| What this does NOT prove | Arbitrary privileged SQL bypassing the name lock is not serialized. Application connection registration is unavailable at this package boundary; catalog flags alone do not prove lab_golden registration. Legacy session-only API does not gain persistent crash recovery. |

## Merge danger
All tools reusing clone names must hold `pg_advisory_lock(hashtextextended(name, 102))` on the lab maintenance connection across identity checks and DDL. OID 0 is a reserved creation intent; NULL remains an unowned legacy record. Mixed-version workers do not understand this convention, so drain old workers before upgrading. No public JSON, REST, CLI, policy or auth contracts changed.

## Checklist
- [x] Spec deviations listed above
- [x] Tests added first
- [x] No gate, invariant or regression fixture weakened
- [x] Public contracts unchanged
- [x] Final validation recorded in PLAN.md
