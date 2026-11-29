# pgairlock diff (T16.3a): plan
Issue: #16   Spec: .ai/specs/2026-11-28-rehearsal.md   Branch: feat/16-diff

## Agreement (before any code)
- Goal / who benefits: a reviewer with two schema dumps gets the DDL that turns the old schema into the new one, as input for plan and lint.
- Scope: `pgairlock diff <old.sql> <new.sql>` (text and `--json` envelope). Supported: add/drop table, add/drop column, column type change, add/drop index, add/drop constraint (a changed index or constraint is dropped and re-added). Everything else that differs is reported as unknown, never ignored.
- Out of scope: running the derived statements through plan and lint (T16.3b, next PR); renames, defaults, nullability, sequences, views, functions, partitioning.
- Success criteria (checkable): golden JSON for a fixture pair covering every supported change and an unknown difference; identical dumps give no statements; exactly one envelope on errors with next_action.
- Sources of truth: issue #16 gap analysis T16.3, `pkg/engine/parse`, `internal/envelope`.
- Proof that will be captured: RED test output, then go build, go vet, go test ./..., private-check.

## Phases
- [x] 1. failing tests (RED)
- [x] 2. implementation (GREEN)
- [x] 3. refactor, docs

## Progress
- 2026-11-29: RED: diff unit tests fail to build (no `diff.Schemas`, no `parse.ParseSchema`); CLI tests fail with `unknown command "diff"`.
- 2026-11-29: GREEN: schema model in `parse`, comparison in `diff`, `pgairlock diff` command; golden `internal/cli/testdata/diff/diff.json`.
- 2026-11-29: a real `pg_dump --schema-only` of the lab (PG 17.12) starts with `\restrict <random key>`, which made the whole dump one unknown statement. RED test for it, then the schema parser blanks `\restrict` / `\unrestrict` lines. Two dumps of the same database now diff to nothing.

## Decisions / open questions
- The schema model lives in `pkg/engine/parse` (the only parser importer); the comparison is in `pkg/engine/diff` and uses only parse types.
- Statements that are not modeled are compared by their deparsed text; any one present in only one dump is unknown.

## Friction log
- `\restrict` in pg_dump 17.6+ output is invisible in hand-written fixtures; found only by diffing a real dump.
