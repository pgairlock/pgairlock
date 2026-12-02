<!-- pgairlock-proof -->
### pgairlock CR-1: RED: do not approve

_evidence from this workload on this clone_

_Stall budgets judge the longest heavyweight-lock wait of a probe (lock\_wait/v1); total latency is shown, not budgeted._

**Plan**

| # | File | Operation | Lock | Statement |
|---|---|---|---|---|
| 1 | ` V1__incident.sql ` | ` drop_constraint ` | ACCESS EXCLUSIVE | ` ALTER TABLE invoice_drafts DROP CONSTRAINT pro_invoices_customer_id_fkey ` |
| 2 | ` V1__incident.sql ` | ` add_fk ` | SHARE ROW EXCLUSIVE | ` ALTER TABLE invoice_drafts   ADD CONSTRAINT invoice_drafts_customer_id_fkey   FOREIGN KEY (customer_id) REFERENCES customers (id) ` |

**Invariants**

| Status | Invariant | Budget | Measured | Evidence |
|---|---|---|---|---|
| HELD | ` read_stall_budget.public.invoice_drafts ` | 200 ms | lock wait 0–1.457 ms (O-9), total 1.022 ms (O-8) | O-8, O-9 |
| HELD | ` read_stall_budget.public.customers ` | 200 ms | lock wait 0–1.215 ms (O-13), total 0.99 ms (O-12) | O-12, O-13 |
| HELD | ` write_stall_budget.public.invoice_drafts ` | 200 ms | lock wait 0–1.468 ms (O-11), total 0.948 ms (O-10) | O-10, O-11 |
| HELD | ` write_stall_budget.public.customers ` | 200 ms | lock wait 0–1.232 ms (O-15), total 0.947 ms (O-14) | O-14, O-15 |
| HELD | ` rows_preserved.public.invoice_drafts ` | — | — | O-25, O-26 |
| HELD | ` rows_preserved.public.customers ` | — | — | O-29, O-30 |
| HELD | ` data_preserved.public.invoice_drafts ` | — | — | O-27, O-28 |
| HELD | ` data_preserved.public.customers ` | — | — | O-31, O-32 |

**Attacks**

- **ATK-005a** (catalog): BROKE, checks ` read_stall_budget.public.invoice_drafts ` (O-34, O-35, O-36)
  - Tried: a 5000 ms reader on public.invoice\_drafts
  - Expected: reads to wait on locks at most 200 ms and the DDL to commit or give up with 55P03
  - Got: read stall 4997 ms over the 200 ms budget (read lock wait ≥ 4997 ms, judged broken; total read latency 4998 ms; DDL committed)
  - Parameters: ` hold_ms=5000 table=public.invoice_drafts `
- **ATK-005a** (catalog): BROKE, checks ` read_stall_budget.public.customers ` (O-38, O-39, O-40)
  - Tried: a 5000 ms reader on public.customers
  - Expected: reads to wait on locks at most 200 ms and the DDL to commit or give up with 55P03
  - Got: read stall 4993 ms over the 200 ms budget (read lock wait ≥ 4993 ms, judged broken; total read latency 4999 ms; DDL committed)
  - Parameters: ` hold_ms=5000 table=public.customers `

**Warnings** (never change the verdict)
- None reported.

**Not checked** (never changes the verdict)
- application workload replay (not run in v0.1): the measured workload is the read and write probe series the stall budgets are defined over; informational, it does not change the verdict
- declared column\_dropped transformations: column\_dropped declarations are not supported yet; every dropped column breaks data\_preserved
- stall causes other than heavyweight-lock waits: stall budgets judge the probe backends' observed heavyweight-lock waits (evaluation lock\_wait/v1); LWLock waits, buffer pins, I/O, CPU, client and network delay show only in probe\_stall\_ms, and lock waits shorter than the sampler resolution are not seen

Proof ` sha256:fc8e4d452ba9 ` · manifest ` sha256:c0d5b3b9fcb1 `
