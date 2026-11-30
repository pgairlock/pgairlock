<!-- pgairlock-proof -->
### pgairlock CR-3: GREEN: evidence holds

_evidence from this workload on this clone_

**Plan**

| # | File | Operation | Lock | Statement |
|---|---|---|---|---|
| 1 | ` V2__idx.sql ` | ` create_index_concurrently ` | SHARE UPDATE EXCLUSIVE | ` CREATE INDEX CONCURRENTLY customer_interactions_customer_id_idx ON public.customer_interactions (customer_id) ` |

**Invariants**

| Status | Invariant | Budget | Measured | Evidence |
|---|---|---|---|---|
| HELD | ` write_stall_budget.public.customer_interactions ` | 200 ms | 18 ms (O-1) | O-1 |
| HELD | ` no_invalid_index.public.customer_interactions ` | — | — | O-2 |

**Attacks**

- **ATK-003** (catalog): HELD, checks ` no_invalid_index.public.customer_interactions ` (O-2)
  - Tried: Cancelled the concurrent build after 50 ms
  - Expected: the leftover INVALID index to be detected and rebuilt
  - Got: zero invalid indexes after repair
  - Parameters: ` cancel_after_ms=50 repair=true `

**Warnings** (never change the verdict)
- None reported.

**Not checked** (never changes the verdict)
- comments, domains, composite types, non-table grants: outside comparison model
- masking and subsetting: not in v0.1

<details><summary>Model notes (cite observations, never decide the verdict)</summary>

- The concurrent build kept the worst write stall at 18 ms against a 200 ms budget. (O-1)

</details>

Proof ` sha256:fea611fe0f35 ` · manifest ` sha256:303bed8b0a7f `
