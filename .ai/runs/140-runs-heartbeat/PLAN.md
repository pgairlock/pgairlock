# Run heartbeat: plan
Issue: #140   Spec: .ai/specs/2026-11-28-authz.md   Branch: fix/runs-heartbeat

## Agreement (before any code)
- Goal / who benefits: agent rehearsals retain their concurrency slot throughout long execution.
- Scope: run heartbeat migration, store freshness accounting, app heartbeat lifecycle, fake-clock regression tests.
- Out of scope: policy/auth changes, public contracts, protected oracles, workflows.
- Success criteria: fresh runs count beyond 30 minutes; abandoned runs release after 30 seconds; completion stops heartbeat and releases slot.
- Sources of truth: issue #140, authz spec, existing run-limit tests.
- Proof: RED regression, build, integration vet, unit and relevant lab integration tests.

## Phases
- [x] 1. failing tests (RED)
- [x] 2. implementation (GREEN)
- [x] 3. refactor, docs

## Decisions / open questions
- Heartbeat every 10 seconds, stale at 30 seconds. No changes to internal/policy.
- Migration 00010 follows highest migration in local origin/main (00009).
- Each integration test owns a random lab database; cleanup only that database.

## Progress
- Plan recorded before implementation.

- RED: stale run refused with run_concurrency_limit on old code. Restoring the old predicate also made the 31-minute live-run test admit a second run.
- GREEN: both fake-clock regressions pass with race detection. Full app/store integration suite passes with race detection on isolated lab databases.
- Validation: gofmt, go build ./..., go vet -tags integration ./..., go test ./..., private-reference gate, hook tests, and agent-document checks passed.

## Friction log
- Environment: default Go build cache is outside the sandbox; used GOCACHE=/private/tmp/pgairlock-crh-go-cache. Local lab/socket tests require the approved sandbox exception. Increased the test tick rendezvous timeout from 5 to 30 seconds after contention on the shared machine; production timing is unchanged.
