# ATK-005a: lock convoy

Invariant: `read_stall_budget.<table>`. Params: `table` (from the plan), `hold_ms` (1000–30000, default 5000).

## Do
On a fresh clone, session A runs `BEGIN; SELECT 1 FROM <table> LIMIT 1` and keeps the transaction open for `hold_ms`. Read probes run on `<table>` every 10 ms. The migration starts, exactly as authored.

## Expect
- Materialized: the migration backend is seen waiting on a lock with A among its `pg_blocking_pids()`, and a read probe is seen waiting with the migration among its blockers.
- Held: max read stall ≤ budget, and the DDL committed or failed with `55P03` (its own `lock_timeout`).
- Broke: a read stall exceeds the budget (including a timed-out probe).
- Inconclusive: the convoy was not observed, or probe coverage is incomplete.

## Never
A `55P03` here is an attack outcome on the attack clone, not a failed migration of the rehearsal.

Bad: `bad.sql` (no `lock_timeout`). Good: `good.sql` (`SET lock_timeout = '50ms'`).
