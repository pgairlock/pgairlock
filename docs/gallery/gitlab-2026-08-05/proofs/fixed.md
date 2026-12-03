<!-- pgairlock-proof -->
### pgairlock CR-1: GREEN: evidence holds

_evidence from this workload on this clone_

_Stall budgets judge the longest heavyweight-lock wait of a probe (lock\_wait/v1); total latency is shown, not budgeted._

**Plan**

| # | File | Operation | Lock | Statement |
|---|---|---|---|---|
| 2 | ` V2__fixed.sql ` | ` drop_index ` | ACCESS EXCLUSIVE | ` DROP INDEX releases_account_id_tmp_idx ` |
| 3 | ` V2__fixed.sql ` | ` drop_constraint ` | ACCESS EXCLUSIVE | ` ALTER TABLE releases DROP CONSTRAINT releases_account_id_tmp_fk ` |

**Invariants**

| Status | Invariant | Budget | Measured | Evidence |
|---|---|---|---|---|
| HELD | ` read_stall_budget.public.releases ` | 200 ms | lock wait 28.418–33.253 ms (O-9), total 33.475 ms (O-8) | O-8, O-9 |
| HELD | ` write_stall_budget.public.releases ` | 200 ms | lock wait 28.392–33.266 ms (O-11), total 33.542 ms (O-10) | O-10, O-11 |
| HELD | ` rows_preserved.public.releases ` | — | — | O-25, O-26 |
| HELD | ` data_preserved.public.releases ` | — | — | O-27, O-28 |
| HELD | ` read_stall_budget.public.accounts ` | 200 ms | lock wait 28.382–33.306 ms (O-13), total 33.583 ms (O-12) | O-12, O-13 |
| HELD | ` write_stall_budget.public.accounts ` | 200 ms | lock wait 28.416–33.309 ms (O-15), total 33.514 ms (O-14) | O-14, O-15 |
| HELD | ` rows_preserved.public.accounts ` | — | — | O-29, O-30 |
| HELD | ` data_preserved.public.accounts ` | — | — | O-31, O-32 |

**Attacks**

- **ATK-005a** (catalog): HELD, checks ` read_stall_budget.public.releases ` (O-34, O-35, O-36)
  - Tried: a 5000 ms reader on public.releases
  - Expected: reads to wait on locks at most 200 ms and the DDL to commit or give up with 55P03
  - Got: read stall 42 ms within the 200 ms budget (read lock wait ≥ 42 ms, judged held; total read latency 43 ms; DDL failed with 55P03)
  - Parameters: ` hold_ms=5000 table=public.releases `
- **ATK-005a** (catalog): HELD, checks ` read_stall_budget.public.accounts ` (O-38, O-39, O-40)
  - Tried: a 5000 ms reader on public.accounts
  - Expected: reads to wait on locks at most 200 ms and the DDL to commit or give up with 55P03
  - Got: read stall 43 ms within the 200 ms budget (read lock wait ≥ 43 ms, judged held; total read latency 47 ms; DDL failed with 55P03)
  - Parameters: ` hold_ms=5000 table=public.accounts `
- **ATK-006** (catalog): HELD, checks ` write_stall_budget.public.releases ` (O-42, O-43, O-44)
  - Tried: a 5000 ms SHARE UPDATE EXCLUSIVE blocker (autovacuum-style) on public.releases
  - Expected: writes to wait on locks at most 200 ms and the DDL to commit or give up with 55P03
  - Got: write stall 42 ms within the 200 ms budget (write lock wait ≥ 42 ms, judged held; total write latency 43 ms; DDL failed with 55P03)
  - Parameters: ` hold_ms=5000 table=public.releases `
- **ATK-006** (catalog): HELD, checks ` write_stall_budget.public.accounts ` (O-46, O-47, O-48)
  - Tried: a 5000 ms SHARE UPDATE EXCLUSIVE blocker (autovacuum-style) on public.accounts
  - Expected: writes to wait on locks at most 200 ms and the DDL to commit or give up with 55P03
  - Got: write stall 38 ms within the 200 ms budget (write lock wait ≥ 38 ms, judged held; total write latency 47 ms; DDL failed with 55P03)
  - Parameters: ` hold_ms=5000 table=public.accounts `

**Warnings** (never change the verdict)
- None reported.

**Not checked** (never changes the verdict)
- application workload replay (not run in v0.1): the measured workload is the read and write probe series the stall budgets are defined over; informational, it does not change the verdict
- declared column\_dropped transformations: column\_dropped declarations are not supported yet; every dropped column breaks data\_preserved
- stall causes other than heavyweight-lock waits: stall budgets judge the probe backends' observed heavyweight-lock waits (evaluation lock\_wait/v1); LWLock waits, buffer pins, I/O, CPU, client and network delay show only in probe\_stall\_ms, and lock waits shorter than the sampler resolution are not seen

Proof ` sha256:5b0d1886518a ` · manifest ` sha256:2e1e1ed9cbff `
