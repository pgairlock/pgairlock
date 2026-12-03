# ATK-005b: blocked writes during an index build

Invariant: `write_stall_budget.<table>`. Params: `table`.

## Do
On a fresh clone, run the migration while write probes run on `<table>` every 10 ms. Every ~2 ms the migration backend's row in `pg_stat_progress_create_index` is read; the build window runs from the first to the last sample in a phase after `initializing`.

## Expect
The budget is judged on how long a write waited for a heavyweight lock, measured as a lower and an upper bound. Total latency is only reported.

- Broke: a write during the build window is proven to have waited on a lock for longer than the budget (lower bound over budget).
- Held: the build window overlapped at least one write slot, coverage was complete (no probe error, timeout or gap, no lost lock sampler), and no write can have waited on a lock for longer than the budget (every upper bound within it).
- Inconclusive: anything else, for example no build window or no overlap (table too small), incomplete coverage, or bounds on both sides of the budget.

Bad: `bad.sql` (plain `CREATE INDEX`). Good: `good.sql` (`CREATE INDEX CONCURRENTLY` in a no-transaction file).
