# PGA011 and nullability diff: plan
Spec: .ai/specs/2026-11-28-rehearsal.md (operation/lock table); user task
Branch: feat/pga011-not-null

## Agreement (before any code)
- Goal: expose unsafe NOT NULL migrations, including changes derived from dumps.
- Scope: PGA011 registry package, fixtures, docs; AST-derived column nullability diff; lab evidence.
- Out of scope: protected fixtures, workflows, README, public flags/schemas, dependencies, automatic check-implication analysis.
- Success: existing-table unsafe ADD and SET produce findings with fixes; new tables and defaults are exempt from ADD finding; diff derives SET/DROP and preserves unrelated unknown differences.
- Sources: task, rehearsal spec, existing rule and diff patterns.
- Proof: failing unit tests first; PG17 safe-sequence debug diagnostic and lock check; derived DDL catalog comparison; build/vet/unit suite.

## Phases
- [x] 1. failing tests (RED)
- [x] 2. implementation (GREEN)
- [x] 3. refactor, docs

## Progress
- Read instructions and available specs. No dedicated lint/diff spec exists in this checkout.

## Decisions / open questions
- SET NOT NULL remains conservative: validated-check implication is PostgreSQL's job; reviewed safe sequences use a reasoned suppression.
- No PR creation or push requested; capture PR template evidence locally.

## Friction log

- RED: new rule tests failed for absent PGA011; nullability diff test failed with unknown column definition.
- GREEN: rule/registry, diff and parse unit tests pass; PG17.12 integration tests pass.
- PG17 diagnostic: existing constraints on column "pga011_lab.value" are sufficient to prove that it does not contain nulls. Negative control has no such diagnostic; ACCESS EXCLUSIVE still held.
- Derived SET/DROP apply to populated tables; resulting catalogs match target definitions.
- gofmt, go build ./..., go vet -tags integration ./... pass.
- go test ./...: only TestDiffJSONGolden fails (expected protected golden update); all other tests pass with local socket access.
- scripts/check-private.sh, scripts/test-hooks.sh, scripts/check-agents.sh pass.
- docsgen generated PGA011 reference successfully in a temporary output directory; site quickstart updated.
- Golden pending: internal/cli/testdata/diff/diff.json. No testdata or existing oracle edited.
