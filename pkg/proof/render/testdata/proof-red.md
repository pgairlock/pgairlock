<!-- pgairlock-proof -->
### pgairlock CR-1: RED: do not approve

_evidence from this workload on this clone_

**Broken**
- write stall 1,580 ms vs budget 200 ms (O-7)

**Plan**

| # | File | Operation | Lock | Statement |
|---|---|---|---|---|
| 1 | ` V2__idx.sql ` | ` create_index ` | SHARE | ` CREATE INDEX customer_interactions_customer_id_idx ON public.customer_interactions (customer_id) ` |

**Invariants**

| Status | Invariant | Budget | Measured | Evidence |
|---|---|---|---|---|
| BROKEN | ` write_stall_budget.public.customer_interactions ` | 200 ms | 1,580 ms (O-7) | O-7 |

**Attacks**

- **ATK-005b** (catalog): BROKE, checks ` write_stall_budget.public.customer_interactions ` (O-7, O-8)
  - Tried: Ran 16 writers during the index build
  - Expected: write stalls under 200 ms
  - Got: a 1580 ms stall with 37 blocked writers
  - Parameters: ` duration_ms=5000 writers=16 `

**Warnings** (never change the verdict)
- None reported.

**Not checked** (never changes the verdict)
- comments, domains, composite types, non-table grants: outside comparison model

<details><summary>Model notes (cite observations, never decide the verdict)</summary>

- A plain CREATE INDEX holds SHARE on the table, so every writer queued behind it for 1.6 s. (O-7, O-8)

</details>

Proof ` sha256:ffc31a670a4b ` · manifest ` sha256:7d1f0c3a9b8e `
