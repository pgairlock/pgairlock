# Review: lock-attributed stalls, round 1
Date: 2026-12-01   Reviewer: independent reviewer (other model family)   Spec: `2026-12-01-lock-attributed-stalls.md`   Issue: #98

| # | Finding | Severity | Decision | Resolution |
|---|---|---|---|---|
| 1 | The evaluator has no engine version to dispatch on; "old rule when lock evidence is absent" would be inferred, not explicit. | high | accepted | Explicit `evaluation` mode in the proof, covered by the digest; dispatch everywhere stall observations are read. L-AC6. |
| 2 | Healthy polling can still give a false held (a 203 ms wait estimated under 200 ms; several episodes). | high | accepted | Lower and upper bounds per sample, summed over episodes; broken / held / unobserved from the bounds. L-AC4. |
| 3 | Successful polls do not prove coverage (missing rows, stale snapshots, reconnects). | high | accepted | Autocommit polls, PID generations, `query_start` match; missing data is unknown. L-AC5. |
| 4 | Sampler and probe lifetimes differ; sample tails go unsampled. | high | accepted | Sampler spans the widened judging window until in-flight samples end. |
| 5 | A lock seen near timeout does not prove a timeout-length lock wait; the timeout rule contradicted itself. | high | accepted | R-AC8 revised: broken only from the lock-wait lower bound; otherwise unobserved. |
| 6 | `Lock` is a wait class, not causality; the "slow machine cannot turn red" claim was too strong. | medium | accepted | Metric defined as observed heavyweight-lock waiting; `wait_event` and blockers recorded; excluded classes listed. L-AC7. |
| 7 | L-AC2 cannot be an unconditional pass^3 gate under unspecified load. | medium | accepted | Bounded, measured load; never broken; must exercise an over-budget non-lock sample. |
| 8 | L-AC1 and L-AC5 timing claims were not established. | medium | accepted | Controlled blocker synchronised on the observed wait; PG 14–18 once #234 lands. L-AC1, L-AC8. |
| 9 | Schema change is more than new observation types; needs a contract issue. | medium | accepted | Optional fields with conditional requirement, documented reader behaviour, `needs-human` issue first. |
| 10 | Failure precedence underspecified: sampler failure must not erase a proven break. | medium | accepted | Proven breaks persist; L-AC3 covers before, mid-window and after a break. |
