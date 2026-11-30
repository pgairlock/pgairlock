<!-- pgairlock-proof -->
### pgairlock CR-2: AMBER: incomplete evidence

_evidence from this workload on this clone_

**At risk**
- read stall ≥ 150 ms vs budget 200 ms (O-1)
- write probe error: write probe connection reset by peer (O-3)

**Plan**

| # | File | Operation | Lock | Statement |
|---|---|---|---|---|
| 1 | ` V3__add_note.sql ` | ` add_column ` | ACCESS EXCLUSIVE | ` ALTER TABLE public.orders ADD COLUMN note text ` |

**Invariants**

| Status | Invariant | Budget | Measured | Evidence |
|---|---|---|---|---|
| UNOBSERVED | ` read_stall_budget.public.orders ` | 200 ms | ≥ 150 ms (O-1) | O-1 |
| HELD | ` write_stall_budget.public.orders ` | 200 ms | 12 ms (O-2) | O-2, O-3 |

**Attacks**

- **ATK-005a** (catalog): INCONCLUSIVE, checks ` read_stall_budget.public.orders ` (O-1)
  - Tried: Held a 3 s reader before the ALTER
  - Expected: the lock wait to stay under budget
  - Got: the trial ended while the read probe was still blocked (150 ms so far)
  - Parameters: ` long_reader_ms=3000 `

**Warnings** (never change the verdict)
- write probe lost its connection once; the stall it would have seen is unknown (O-3)

**Not checked** (never changes the verdict)
- vacuum, time and production traffic distribution: synthetic workload on a lab clone

Proof ` sha256:b9428d30c473 ` · manifest ` sha256:2e4f6a8c0b1d `
