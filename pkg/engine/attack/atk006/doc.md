# ATK-006: autovacuum-style blocker

Invariant: `write_stall_budget.<table>`. Params: `table` (from the plan), `hold_ms` (1000–30000, default 5000).

## Do
On a fresh clone, session B runs `BEGIN; LOCK TABLE <table> IN SHARE UPDATE EXCLUSIVE MODE` and keeps the transaction open for `hold_ms`: the lock an autovacuum holds, kept like an anti-wraparound autovacuum keeps it (it does not give way to a waiting DDL). Write probes run on `<table>` every 10 ms. The migration starts, exactly as authored.

## Expect
- Materialized: the migration backend is seen waiting on a lock with B among its `pg_blocking_pids()`, and a write probe is seen waiting with the migration among its blockers.
- Held: max write stall ≤ budget, complete coverage, and the DDL committed or failed with `55P03` (its own `lock_timeout`).
- Broke: a write stall exceeds the budget (including a timed-out probe), or after materialization the DDL failed with a SQLSTATE other than `55P03`.
- Inconclusive: the convoy was not observed, or probe coverage is incomplete.

## Never
B is a stand-in for the lock, not a vacuum: reports never claim that autovacuum ran. A `55P03` here is an attack outcome on the attack clone, not a failed migration of the rehearsal.

Required for statements whose lock conflicts with `SHARE UPDATE EXCLUSIVE` and with writes: `SHARE`, `SHARE ROW EXCLUSIVE`, `ACCESS EXCLUSIVE`.

Bad: `bad.sql` (plain `CREATE INDEX`, no `lock_timeout`). Good: `good.sql` (`SET lock_timeout = '50ms'`).
