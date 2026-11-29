# Lab and digest coverage: plan
Issue: #4, #3   Spec: .ai/specs/2026-11-28-rehearsal.md; schema/proof.v1.json   Branch: fix/4-force-digest

## Agreement (before any code)
- Goal / who benefits: maintainers can detect lab safety and proof digest regressions.
- Scope: T4.2 CLI refusal with unchanged template OID and data; T4.3 sentinel rows in every lab table and default size; T3.4 reflection-enforced top-level Proof field mutation coverage.
- Out of scope: other gap tasks, schema/API changes, protected attack oracles, database execution, pushing.
- Success criteria: refusal is nonzero and diagnostic; OID and both table digests unchanged; each lab table contains its sentinel; default interactions are at least 2,000,000; every Proof field except ProofDigest changes its digest.
- Sources of truth: user-provided gap analyses (T4.2, T4.3, T3.4), rehearsal spec, proof schema, existing CLI defaults.
- Proof that will be captured: RED from reflection guard on incomplete mutation table; GREEN unit tests; build, vet, integration-tag vet and compile-only checks. Integration tests will not run without PGAIRLOCK_TEST_DSN.

## Phases
- [x] 1. failing tests (RED)
- [x] 2. complete regression coverage (GREEN)
- [x] 3. validation and one commit

## Decisions / open questions
- Preserve the existing 2,000,000 interactions / 50,000 customers defaults; sentinel rows are additional rows.
- Existing behavior requires coverage, not production changes. RED demonstrates the missing test cases, not a runtime defect.

## Friction log
- Database runtime evidence unavailable: no integration DSN supplied.

## Progress
- RED: reflection guard on the original five mutation cases failed for Schema, Label, Change, Trials, Invariants, Attacks, Warnings and Runs. Full output retained in the commit message.
- GREEN: completed all 13 digest-bearing field cases; ProofDigest exclusion remains separately tested. CLI defaults checked without a database.
- Added CLI refusal/OID/digest assertions, catalog-discovered sentinel coverage, and actual default-size integration row counts.
- Validation: go build ./..., go vet ./..., go vet -tags integration ./... passed. go test ./... passed after allowing local TCP listeners required by existing unit tests; the first sandboxed run failed on bind permissions.
- Integration: go test -tags integration -exec /usr/bin/true ./... passed (compile only). Database tests were not run because PGAIRLOCK_TEST_DSN was unavailable.
- Repository gates: private check, hook tests, agent checks and git diff --check passed. No protected oracle files changed.
