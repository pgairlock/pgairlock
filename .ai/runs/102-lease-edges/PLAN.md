# Lease edges: plan
Issue: #102 (majors from #82)   Spec: .ai/specs/2026-11-28-rehearsal.md, Clone section   Branch: fix/82-lease-edges

## Agreement (before any code)
- Goal / who benefits: lab users can recover abandoned clones without stale workers deleting a successor's work.
- Scope: clone package create/drop serialization, takeover fencing, durable create intent, source validation, cleanup heartbeats and exit paths. Each numbered user item gets its own commit.
- Out of scope: protected oracles, workflows, README, public API/CLI/schema contracts, policy/auth, non-lab databases, pushing.
- Success criteria (checkable): targeted new integration regressions demonstrate the reported failure before fixes; name/OID checks run under a common database-name lock; two waiters cannot fence a successor; create intent survives interruption; invalid source flags are refused; cleanup and timeout behavior match the spec.
- Sources of truth: user task and rehearsal spec Clone protocol (no separate clone spec exists in .ai/specs).
- Proof that will be captured: RED/GREEN results below; gofmt, build, integration vet, unit tests and requested clone/rehearse race suite.

## Phases
- [ ] 1. failing tests (RED), individually for each item
- [ ] 2. implementation (GREEN), separate commits
- [ ] 3. final validation and limitations

## Decisions / open questions
- Database-name advisory locks serialize cooperating clone operations; arbitrary privileged SQL must follow the same locking convention to participate.
- The connection registration lives outside pkg/engine/clone; inspect the boundary before claiming registration validation.

## Progress
- Read AGENTS.md, rehearsal Clone protocol, current lease/create/drop/sweep implementation and existing integration helpers.

## Friction log
- Default Go cache is outside writable roots; use a dedicated /tmp cache.
- Item 1 RED: `TestDropWaitsForNameLockAndRechecksOID` failed with `drop bypassed name lock: <nil>`; GREEN after common name locking across create/drop and pending cleanup. Advisory locking protects cooperating name reusers, not arbitrary administrator SQL.
- Item 2 RED: delayed waiter terminated the successor (`lease_lost`, SQLSTATE 57P01). GREEN: snapshot backend identities (PID + backend_start) under the expired-holder predicate; never rediscover victims by advisory key after waiting. Backend application identities include server and holder. Two-waiter test checks increasing tokens and stale-step refusal; existing stale-holder test passes.
- Item 3 RED: sweep missed a committed CREATE before OID recording. GREEN: reserve an absent name before CREATE under the common name lock, using OID 0 as explicit intent; sweep recognizes this state, while NULL legacy records remain unowned. Existing-name refusal and OID-protected pending cleanup still pass. Arbitrary privileged name reuse outside the advisory-lock protocol is outside this guarantee.
- Item 4 RED: both create APIs accepted `IS_TEMPLATE true ALLOW_CONNECTIONS true`; GREEN after requiring both catalog flags. Already-correct rejection of non-templates is covered in the same new test. Unimplemented: application `lab_golden` registration is not available at the clone boundary (registry has encrypted DSNs in internal/store, separate from the lab); wiring and validating this requires an adapter/rehearsal change outside the requested package scope. No fake registry or implicit registration added.
- Item 5 RED: pending cleanup expired its token; Step panic retained both heartbeat and advisory lock; 100 ms WaitTimeout took 2.03 s. GREEN under `-race`: cleanup runs through Step, panic stops heartbeats and closes owned connections, Release serializes with connection use, and Acquire has an end-to-end wait deadline. Release without cleanup already preserved the clone record; new test verifies successor cleanup, so no destructive Release behavior was added.
