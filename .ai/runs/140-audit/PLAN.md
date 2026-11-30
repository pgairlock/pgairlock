# 140-audit: plan
Issue: #140   Spec: .ai/specs/2026-11-28-rehearsal.md, .ai/specs/2026-11-28-attacks-core.md   Branch: chore/140-audit

## Agreement (before any code)
- Goal / who benefits: give maintainers an evidence-based disposition of every issue body/comment follow-up.
- Scope: audit current code/tests/history; fix small remaining implementation defects in separate commits; verify README limitations link.
- Out of scope: protected oracles/goldens, workflows, public-contract changes, ATK-003 policy decision, pushing or merging.
- Success criteria: every item has a status and evidence; small fixes have RED/GREEN tests; required checks run.
- Sources of truth: full #140 body and 13 comments, current code and tests, merged commit history, repository instructions and lessons.
- Proof: AUDIT.md table, RED/GREEN results and build/vet/unit/integration results.

## Phases
- [x] Read instructions, issue and relevant specs; inspect existing fixes.
- [x] Add failing tests for remaining small defects, then implement.
- [x] Validate and commit each item; finalize audit and handoff.

## Decisions / open questions
- ATK-003 IF NOT EXISTS is explicitly reserved for the maintainer.
- Schema JSON description clarification requires the repository's contract approval; record it without changing contracts.
- Unknown DROP INDEX IF EXISTS cannot establish absence from a partial registry; retain fail-closed behavior.

## Progress
- 2026-11-30: `14eef7d`, unresolved table rename regression RED (public/app owners), GREEN after invalidation; full plan package passes.
- 2026-11-30: `fee8587`, nullable-primary-key advice regression RED, GREEN after ordered CHECK/VALIDATE/SET NOT NULL guidance.
- 2026-11-30: build, integration-tag vet, full unit suite, touched-package integration-tag checks, diff and targeted checksum integration checks pass. Audit records remaining maintainer items; no push.
