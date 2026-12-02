<!-- pgairlock-proof -->
### pgairlock CR-1: GREEN: evidence holds

_evidence from this workload on this clone_

_Stall budgets judge the longest heavyweight-lock wait of a probe (lock\_wait/v1); total latency is shown, not budgeted._

**Plan**

| # | File | Operation | Lock | Statement |
|---|---|---|---|---|
| 2 | ` V2__fixed.sql ` | ` drop_constraint ` | ACCESS EXCLUSIVE | ` ALTER TABLE invoice_drafts DROP CONSTRAINT pro_invoices_customer_id_fkey ` |
| 3 | ` V2__fixed.sql ` | ` add_fk_not_valid ` | SHARE ROW EXCLUSIVE | ` ALTER TABLE invoice_drafts   ADD CONSTRAINT invoice_drafts_customer_id_fkey   FOREIGN KEY (customer_id) REFERENCES customers (id) NOT VALID ` |
| 4 | ` V2__fixed.sql ` | ` validate_constraint ` | SHARE UPDATE EXCLUSIVE | ` ALTER TABLE invoice_drafts VALIDATE CONSTRAINT invoice_drafts_customer_id_fkey ` |

**Invariants**

| Status | Invariant | Budget | Measured | Evidence |
|---|---|---|---|---|
| HELD | ` read_stall_budget.public.invoice_drafts ` | 200 ms | lock wait 0–1.269 ms (O-9), total 0.936 ms (O-8) | O-8, O-9 |
| HELD | ` read_stall_budget.public.customers ` | 200 ms | lock wait 0–1.222 ms (O-13), total 0.867 ms (O-12) | O-12, O-13 |
| HELD | ` write_stall_budget.public.invoice_drafts ` | 200 ms | lock wait 0–1.315 ms (O-11), total 0.904 ms (O-10) | O-10, O-11 |
| HELD | ` write_stall_budget.public.customers ` | 200 ms | lock wait 0–1.388 ms (O-15), total 0.963 ms (O-14) | O-14, O-15 |
| HELD | ` rows_preserved.public.invoice_drafts ` | — | — | O-25, O-26 |
| HELD | ` rows_preserved.public.customers ` | — | — | O-29, O-30 |
| HELD | ` data_preserved.public.invoice_drafts ` | — | — | O-27, O-28 |
| HELD | ` data_preserved.public.customers ` | — | — | O-31, O-32 |

**Attacks**

- **ATK-005a** (catalog): HELD, checks ` read_stall_budget.public.invoice_drafts ` (O-34, O-35, O-36)
  - Tried: a 5000 ms reader on public.invoice\_drafts
  - Expected: reads to wait on locks at most 200 ms and the DDL to commit or give up with 55P03
  - Got: read stall 42 ms within the 200 ms budget (read lock wait ≥ 42 ms, judged held; total read latency 44 ms; DDL failed with 55P03)
  - Parameters: ` hold_ms=5000 table=public.invoice_drafts `
- **ATK-005a** (catalog): HELD, checks ` read_stall_budget.public.customers ` (O-38, O-39, O-40)
  - Tried: a 5000 ms reader on public.customers
  - Expected: reads to wait on locks at most 200 ms and the DDL to commit or give up with 55P03
  - Got: read stall 42 ms within the 200 ms budget (read lock wait ≥ 42 ms, judged held; total read latency 43 ms; DDL failed with 55P03)
  - Parameters: ` hold_ms=5000 table=public.customers `

**Warnings** (never change the verdict)
- None reported.

**Not checked** (never changes the verdict)
- application workload replay (not run in v0.1): the measured workload is the read and write probe series the stall budgets are defined over; informational, it does not change the verdict
- declared column\_dropped transformations: column\_dropped declarations are not supported yet; every dropped column breaks data\_preserved
- stall causes other than heavyweight-lock waits: stall budgets judge the probe backends' observed heavyweight-lock waits (evaluation lock\_wait/v1); LWLock waits, buffer pins, I/O, CPU, client and network delay show only in probe\_stall\_ms, and lock waits shorter than the sampler resolution are not seen

Proof ` sha256:d23189ef6f98 ` · manifest ` sha256:0c7b1ed86ebb `
