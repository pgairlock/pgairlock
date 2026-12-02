<!-- pgairlock-proof -->
### pgairlock CR-1: RED: do not approve

_evidence from this workload on this clone_

_Stall budgets judge the longest heavyweight-lock wait of a probe (lock\_wait/v1); total latency is shown, not budgeted._

**Broken**
- read lock wait 2,161.425–2,169.4 ms vs budget 200 ms, coverage incomplete: sample 2: poll gap 34.616ms over 3x the interval (O-9); total 2,169.455 ms (O-8)
- write lock wait 2,160.454–2,171.203 ms vs budget 200 ms, coverage incomplete: sample 2: poll gap 34.616ms over 3x the interval (O-11); total 2,171.207 ms (O-10)

**Plan**

| # | File | Operation | Lock | Statement |
|---|---|---|---|---|
| 1 | ` V1__incident.sql ` | ` add_column ` | ACCESS EXCLUSIVE | ` ALTER TABLE events ADD COLUMN source_ref text ` |
| 2 | ` V1__incident.sql ` | ` create_index ` | SHARE | ` CREATE INDEX events_source_ref_request_key_idx ON events (source_ref, request_key) ` |

**Invariants**

| Status | Invariant | Budget | Measured | Evidence |
|---|---|---|---|---|
| BROKEN | ` read_stall_budget.public.events ` | 200 ms | lock wait 2,161.425–2,169.4 ms (O-9), total 2,169.455 ms (O-8) | O-8, O-9 |
| BROKEN | ` write_stall_budget.public.events ` | 200 ms | lock wait 2,160.454–2,171.203 ms (O-11), total 2,171.207 ms (O-10) | O-10, O-11 |
| HELD | ` rows_preserved.public.events ` | — | — | O-21, O-22 |
| HELD | ` data_preserved.public.events ` | — | — | O-23, O-24 |

**Attacks**

- **ATK-005a** (catalog): BROKE, checks ` read_stall_budget.public.events ` (O-26, O-27, O-28)
  - Tried: a 5000 ms reader on public.events
  - Expected: reads to wait on locks at most 200 ms and the DDL to commit or give up with 55P03
  - Got: read stall 5935 ms over the 200 ms budget (read lock wait ≥ 5935 ms, judged broken; total read latency 5939 ms; DDL committed)
  - Parameters: ` hold_ms=5000 table=public.events `
- **ATK-005b** (catalog): BROKE, checks ` write_stall_budget.public.events ` (O-30, O-31, O-32, O-33)
  - Tried: writes on public.events during a 1093 ms index build (1 slots inside)
  - Expected: in-window write stalls at most 200 ms
  - Got: an in-window write stall of 1098 ms exceeds the 200 ms budget; out-of-window max 0 ms (reported only)
  - Parameters: ` table=public.events `

**Warnings** (never change the verdict)
- None reported.

**Not checked** (never changes the verdict)
- application workload replay (not run in v0.1): the measured workload is the read and write probe series the stall budgets are defined over; informational, it does not change the verdict
- declared column\_dropped transformations: column\_dropped declarations are not supported yet; every dropped column breaks data\_preserved
- stall causes other than heavyweight-lock waits: stall budgets judge the probe backends' observed heavyweight-lock waits (evaluation lock\_wait/v1); LWLock waits, buffer pins, I/O, CPU, client and network delay show only in probe\_stall\_ms, and lock waits shorter than the sampler resolution are not seen

Proof ` sha256:b609c989408f ` · manifest ` sha256:06dd7a3571f3 `
