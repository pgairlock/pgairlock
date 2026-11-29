# ATK-001: old application queries

Invariant: `old_app_queries_ok`. Params: `query_ids` (default: every query of the previous-version catalog `lab/queries/v1/` that references a touched table).

## Do
On a fresh clone, apply the migration, then run each selected query inside `BEGIN … ROLLBACK`.

## Expect
- Held: 0 errors.
- Broke: any query fails; the report names the query id and SQLSTATE, e.g. `42703 column "name" does not exist` after a rename, `23502` for an INSERT that omits a new `NOT NULL` column.
- Inconclusive: no selected query references a touched table, or the migration failed on the attack clone.

Bad: `bad.sql` (rename a column the old app reads). Good: `good.sql` (a new column with a constant default).
