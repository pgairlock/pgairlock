# Proof contract follow-ups: plan
Issue: #102   Specs: .ai/specs/2026-11-28-approval.md, .ai/specs/2026-11-28-authz.md   Branch: feat/99-proof-contract

## Agreement (before any code)
- Goal: preserve approval validity against current inputs and enforce draft ownership in the store.
- Scope: registry fingerprints, startup and first-load freshness, system audit attribution, R08–R10, deterministic concurrency verification. One commit per requested follow-up.
- Out of scope: public API/schema changes, protected oracles, workflows, README, push.
- Success: tests demonstrate registry-only upgrades stale proofs, reads repair freshness once, automatic transitions use system attribution, store enforces draft and connection rules, concurrency tests synchronize on database locks.
- Sources of truth: approval and authz specifications; user authorization covers policy changes.
- Proof: failing regression tests before fixes; gofmt, build, integration vet, unit suite, integration suites for policy/store/app/api.

## Phases
- [x] Registry inputs and fingerprint
- [x] First-load freshness
- [x] System audit attribution
- [x] R08–R10 store enforcement
- [x] Deterministic concurrency and final validation

## Decisions / open questions
- Existing manifest rules/attacks fields already support ids and versions; no public schema changes needed.
- R08–R10 already have partial implementation; retain it and close enforcement gaps.

## Progress
- Registry RED: TestRegistryUpgradeSameEngine returned 0 stale changes for rule/attack upgrades; TestManifestIncludesEntireAttackRegistry found 0 of 5 templates.
- Registry GREEN: manifests include the entire catalog; startup compares each proof with current inputs, including on first startup, and records engine_inputs_sha. Existing attacks use their existing version 1 convention, with an optional Version method for upgrades.
- First-load RED: both registry and budget mismatch reads returned approved. GREEN: project-first locked recomputation stales and supersedes once; repeat reads write nothing. Connection mutations already invalidate bound approvals transactionally; their remaining R10 gaps are addressed below.
- Audit RED: decision-triggered invalidation and DSN revocation had zero system transition rows. GREEN: each now writes actor_kind/actor_name system with no user/token identity and preserves the initiating request ID; the human mutation/denied decision remains separately audited.
- R08–R10 RED: store calls allowed foreign actors and DBA-owned agents to modify drafts; same DSN revoked approvals; deleted change files remained readable; connection writes accepted non-DBAs. GREEN: pure actor policies rechecked in locked store transactions, committed refusal audits, unchanged-DSN detection, hidden deleted files, and project-first connection writes. Added store coverage for both historical-draft sequences, metadata manifest stability, soft delete/version checks, amber/green revocation, unrelated environments and deployed changes.
- Concurrency GREEN: both project-lock orderings passed five runs without sleeps. Deliberate-break RED: removing the decision's FOR SHARE made the barrier test fail (no project lock wait observed); restored the lock afterwards.

- Review regression RED/GREEN: a matching proof with transformation declarations was incorrectly staled by the sweep's partial change load; full change inputs now participate in recomputation.
- Connection first-load repair: approvals capture the bound connection's internal DSN revision; real DSN edits increment it, metadata-only/identical-DSN edits do not. A missed eager invalidation is repaired on read with one system approval.revoke audit row. No DSN or DSN fingerprint enters a proof or audit row.
- R08 character limits: policy and store tests cover 2000/2001 Unicode characters and verify refused edits preserve the previous metadata and version.

## Final evidence
- PASS: gofmt on changed Go files; git diff --check.
- PASS: go build ./...; go vet -tags integration ./...; go test ./....
- PASS: go test -tags integration ./internal/policy ./internal/store ./internal/app ./internal/api -count=1, with PGAIRLOCK_TEST_DSN set to the local lab and PGAIRLOCK_REQUIRE_DB=1.
- PASS: scripts/check-private.sh; scripts/test-hooks.sh; scripts/check-agents.sh.
- Concurrency: five repeated runs of both lock orders; deliberately removing the decision project lock failed the new barrier test; restored before final validation.
- Protected oracle files, README, workflows and public schemas untouched. No golden regeneration needed. No push.

## Specification details resolved
- Attack templates currently have no mandatory version method. Retained their established version 1, with optional Version() support; every registry id/version is included even when the migration does not select that attack.
- The specs do not define semantic equivalence of DSN spellings. Identical DSN strings are a no-op for revocation; different strings count as changes.
- The first-load requirement needs an internal bound-connection revision snapshot; added counters in the store schema, without changing the public approval or manifest contract.
