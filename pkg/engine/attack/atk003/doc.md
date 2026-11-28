# ATK-003: interrupt and recover CREATE INDEX CONCURRENTLY

Invariant: `no_invalid_index.<table>` (observation `invalid_indexes_after_repair` = 0). Params: `table`, `cancel_in_phase` (`building index`).

## Do
On a fresh clone (as the least-privilege rehearse role), run the file's statements before the `CREATE INDEX CONCURRENTLY`, start it, and poll `pg_stat_progress_create_index` for its backend. In the first `building index: …` phase, cancel it with `pg_cancel_backend` (never terminate). Then:
1. confirm the cancel (SQLSTATE `57014`);
2. detect the invalid index the cancel left (`pg_index.indisvalid = false`);
3. repair: `DROP INDEX CONCURRENTLY` each invalid index, then retry the statement as authored;
4. require that no invalid index is left.

## Expect
- Held: cancel confirmed, an invalid index detected, repair succeeded, 0 invalid indexes.
- Broke: the repair failed (e.g. `23505` for a unique index on duplicate values), or an invalid index remains.
- Inconclusive: no build phase observed before the statement finished (table too small), the cancel was not confirmed, or no invalid index appeared.

Bad: `bad.sql` (unique index on a column with duplicates: the retry cannot succeed). Good: `good.sql` (plain concurrent index).
