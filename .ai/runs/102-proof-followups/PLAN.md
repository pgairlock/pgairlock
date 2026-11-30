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
- [ ] Registry inputs and fingerprint
- [ ] First-load freshness
- [ ] System audit attribution
- [ ] R08–R10 store enforcement
- [ ] Deterministic concurrency and final validation

## Decisions / open questions
- Existing manifest rules/attacks fields already support ids and versions; no public schema changes needed.
- R08–R10 already have partial implementation; retain it and close enforcement gaps.

## Progress
- Registry RED: TestRegistryUpgradeSameEngine returned 0 stale changes for rule/attack upgrades; TestManifestIncludesEntireAttackRegistry found 0 of 5 templates.
- Registry GREEN: manifests include the entire catalog; startup compares each proof with current inputs, including on first startup, and records engine_inputs_sha. Existing attacks use their existing version 1 convention, with an optional Version method for upgrades.
- First-load RED: both registry and budget mismatch reads returned approved. GREEN: project-first locked recomputation stales and supersedes once; repeat reads write nothing. Connection mutations already invalidate bound approvals transactionally; their remaining R10 gaps are addressed below.
- Audit RED: decision-triggered invalidation and DSN revocation had zero system transition rows. GREEN: each now writes actor_kind/actor_name system with no user/token identity and preserves the initiating request ID; the human mutation/denied decision remains separately audited.
- R08–R10 RED: store calls allowed foreign actors and DBA-owned agents to modify drafts; same DSN revoked approvals; deleted change files remained readable; connection writes accepted non-DBAs. GREEN: pure actor policies rechecked in locked store transactions, committed refusal audits, unchanged-DSN detection, hidden deleted files, and project-first connection writes. Added store coverage for both historical-draft sequences, metadata manifest stability, soft delete/version checks, amber/green revocation, unrelated environments and deployed changes.
