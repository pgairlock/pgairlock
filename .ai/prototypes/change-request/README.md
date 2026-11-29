# Prototype review: change request detail

Static build of the console on the fixtures API, rendering the schema's red, amber and green example proofs. Screenshots are 1280×800 (above the fold) and full page, captured headless with `pnpm screenshots` in `web/`.

| File | What it shows |
|---|---|
| `proof-red-above-fold.png`, `proof-red-full.png` | CR-1, plain `CREATE INDEX`: write stall 1580 ms against 200 ms, ATK-005b broke. DBA viewer. |
| `proof-amber-above-fold.png`, `proof-amber-full.png` | CR-2, `ADD COLUMN`: read stall only a lower bound (≥ 150 ms), one probe error, ATK-005a inconclusive. DBA viewer. |
| `proof-green-above-fold.png`, `proof-green-full.png` | CR-3, `CREATE INDEX CONCURRENTLY`: all invariants and attacks held. DBA viewer. |
| `proof-amber-author-disabled.png` | CR-2 seen by the DBA who wrote it: approve and exception disabled with the reason. |
| `proof-green-dark.png` | CR-3 in the dark theme. |
| `queue.png`, `login.png` | Change queue and the login shell. |

## Personas

**[SYNTHETIC] Dana, platform DBA.** Approves schema changes for twelve product teams, most of them written by coding agents. Gets 15–30 change requests a day, reviews them between incidents, and has been burned by a "small index" that blocked checkout writes. Wants to know in seconds: what does it lock, did anything break, what wasn't checked, and is she allowed to approve it.

**[SYNTHETIC] Ade, backend developer.** Their coding agent wrote the migration through MCP. Ade did not write the SQL and is not a DBA. Wants to understand why the change is red and what to change, without waiting for Dana to explain, and to see clearly that only a DBA can approve.

## Walkthrough: can the DBA decide in 30 seconds?

Dana opens CR-1 from the queue (verdict and status visible per row).

1. **0–5 s, verdict.** The first block, top left, reads "Red: do not approve" with an icon and red tone. Text and icon carry the meaning; color is not needed.
2. **5–15 s, why.** Under the verdict: "Broken: write_stall_budget.public.customer_interactions O-7" and "ATK-005b broke … O-7 O-8". The plan row right below shows `create_index` under `SHARE`, so the cause (plain index build blocks writes) is visible without scrolling.
3. **15–20 s, can I act.** The decision panel, top right, has Approve disabled with "The proof is red: approval is not possible." Reject is available.
4. **20–30 s, decide.** Reject → the confirmation shows the change id, verdict, full proof digest and manifest; she types a reason and `CR-1`, confirms.

Amber (CR-2): the reasons list says what is missing (unobserved read stall resting on a lower bound, an inconclusive attack, a probe error), and "Approve" points to "Approve with exception" with a 20-character reason. Green (CR-3): "All 2 required invariant(s) held; all attacks held", Approve is enabled and requires typing `CR-3` after seeing the exact digest and environment.

Ade (developer viewer) sees the same proof with every action disabled and the reason "Only a DBA of this team can approve or reject."

**Result:** on all three proofs the verdict, the reasons with evidence ids, the locking statement and the available action fit in the first 1280×800 screen. Decision time is bounded by reading three lines and typing the change id.

## Open points
- The reasons list is derived from the statuses in the proof; it should come from the server's verdict computation once the API exists, so the console never re-derives a verdict.
- The queue should sort by verdict and age and show the decision needed (approve, exception, none).
- Long statements (many subjects, long SQL) need a collapsed view in the plan table.
