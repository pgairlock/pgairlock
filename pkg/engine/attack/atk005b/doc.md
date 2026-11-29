# ATK-005b: blocked writes during an index build

Invariant: `write_stall_budget.<table>`. Params: `table`.

## Do
On a fresh clone, run the migration while write probes run on `<table>` every 10 ms. Every ~2 ms the migration backend's row in `pg_stat_progress_create_index` is read; the build window runs from the first to the last sample in a phase after `initializing`.

## Expect
- Broke: any write stall over budget (including a timed-out probe).
- Held: the build window overlapped at least one write slot, coverage was complete (no probe error or gap), and the max write stall stayed within budget.
- Inconclusive: no build window observed or no overlap (table too small), or incomplete coverage without a stall over budget.

Bad: `bad.sql` (plain `CREATE INDEX`). Good: `good.sql` (`CREATE INDEX CONCURRENTLY` in a no-transaction file).
