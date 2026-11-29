# pgairlock diff plan + lint (T16.3b): plan
Issue: #16   Spec: .ai/specs/2026-11-28-rehearsal.md   Branch: feat/16-diff-plan

## Agreement (before any code)
- Goal / who benefits: a reviewer who diffs two schema dumps sees, for every derived statement, its operation, lock, required invariants and PGA findings.
- Scope: `pgairlock diff` plans and lints the derived statements (text and `--json`); plan models `DROP INDEX` (plain and CONCURRENTLY) and `ALTER TABLE … DROP CONSTRAINT`; new warning rule PGA010 for a drop+add that may be a rename.
- Out of scope: rehearse filling `plan.Options` indexes and constraints from the clone's catalog (follow-up); undo files learning the forward file's indexes.
- Success criteria (checkable): no derived statement of the golden fixture is unknown; drops of indexes and constraints that the plan cannot attribute to tables stay unknown (fail safe); PGA010 bad and good fixtures.
- Sources of truth: issue #16 T16.3, rehearsal spec operation table, PG 17 lock modes checked on the lab.
- Proof that will be captured: RED output, go build, go vet, go test ./..., integration tests for internal/cli and rehearse, private-check.

## Phases
- [x] 1. failing tests (RED)
- [x] 2. implementation (GREEN)
- [x] 3. refactor, docs

## Progress
- 2026-11-29: lab (PG 17.12): `ALTER TABLE c DROP CONSTRAINT <fk>` holds AccessExclusiveLock on c and on the referenced table; a CHECK drop only on c; `DROP INDEX` AccessExclusiveLock on the index's table; `DROP CONSTRAINT <pk> CASCADE` also locks the referencing table.
- 2026-11-29: RED: plan tests fail to build (no `Options.Indexes`, `DropIndexOp`), PGA010 tests fail to build, CLI diff tests miss the plan lines and PGA codes.
- 2026-11-29: GREEN: unit suite passes.

## Decisions / open questions
- `DROP INDEX` names the index, not the table, and `DROP CONSTRAINT` does not say whether it is a foreign key. They are modeled only when the plan knows the table and the kind (created earlier in the file, or `plan.Options` from the old dump); otherwise they stay unknown so no locked table goes unprobed. `CASCADE` stays unknown.
- `diff` exits 1 on error findings, like `lint`. Derived DDL never sets `lock_timeout`, so PGA006 is expected until the author adds one.

## Friction log
