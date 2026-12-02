<!-- pgairlock-proof -->
### pgairlock CR-1: GREEN: evidence holds

_evidence from this workload on this clone_

_Stall budgets judge the longest heavyweight-lock wait of a probe (lock\_wait/v1); total latency is shown, not budgeted._

**Plan**

| # | File | Operation | Lock | Statement |
|---|---|---|---|---|
| 2 | ` V2__fixed.sql ` | ` add_column ` | ACCESS EXCLUSIVE | ` ALTER TABLE events ADD COLUMN source_ref text ` |
| 3 | ` V2__fixed.sql ` | ` create_index_concurrently ` | SHARE UPDATE EXCLUSIVE | ` CREATE INDEX CONCURRENTLY events_source_ref_request_key_idx ON events (source_ref, request_key) ` |

**Invariants**

| Status | Invariant | Budget | Measured | Evidence |
|---|---|---|---|---|
| HELD | ` read_stall_budget.public.events ` | 200 ms | lock wait 0–2.269 ms (O-9), total 2.365 ms (O-8) | O-8, O-9 |
| HELD | ` write_stall_budget.public.events ` | 200 ms | lock wait 0–1.812 ms (O-11), total 2.24 ms (O-10) | O-10, O-11 |
| HELD | ` rows_preserved.public.events ` | — | — | O-21, O-22 |
| HELD | ` data_preserved.public.events ` | — | — | O-23, O-24 |
| HELD | ` no_invalid_index.public.events ` | — | — | O-26, O-27 |

**Attacks**

- **ATK-003** (catalog): HELD, checks ` no_invalid_index.public.events ` (O-26, O-27)
  - Tried: to interrupt CREATE INDEX CONCURRENTLY on public.events during its build, cancelled in phase "building index: scanning table" (57014) leaving \[public.events\_source\_ref\_request\_key\_idx\] invalid
  - Expected: DROP INDEX CONCURRENTLY + retry to leave every index valid
  - Got: 0 invalid indexes
  - Parameters: ` cancel_in_phase=building index table=public.events `
- **ATK-005a** (catalog): HELD, checks ` read_stall_budget.public.events ` (O-29, O-30, O-31)
  - Tried: a 5000 ms reader on public.events
  - Expected: reads to wait on locks at most 200 ms and the DDL to commit or give up with 55P03
  - Got: read stall 43 ms within the 200 ms budget (read lock wait ≥ 43 ms, judged held; total read latency 45 ms; DDL failed with 55P03)
  - Parameters: ` hold_ms=5000 table=public.events `

**Warnings** (never change the verdict)
- None reported.

**Not checked** (never changes the verdict)
- application workload replay (not run in v0.1): the measured workload is the read and write probe series the stall budgets are defined over; informational, it does not change the verdict
- declared column\_dropped transformations: column\_dropped declarations are not supported yet; every dropped column breaks data\_preserved
- stall causes other than heavyweight-lock waits: stall budgets judge the probe backends' observed heavyweight-lock waits (evaluation lock\_wait/v1); LWLock waits, buffer pins, I/O, CPU, client and network delay show only in probe\_stall\_ms, and lock waits shorter than the sampler resolution are not seen

Proof ` sha256:3d037181b934 ` · manifest ` sha256:19d2a4a57539 `
