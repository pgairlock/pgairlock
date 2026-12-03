# Lock-attributed stalls: budgets judge lock waits, latency stays an observation
Status: reviewed (round 1)
Date: 2026-12-01   Issue: #98   Extends: `2026-11-28-rehearsal.md` (R-AC6, R-AC7)

## TLDR
A stall budget exists to catch a migration that **blocks** reads or writes through locks (plain index builds, DDL queued behind long transactions). Today the probe measures wall-clock latency of a 10 ms probe query, so CPU and I/O starvation of the lab host counts as a stall. On shared CI runners this makes R-AC7 (`CREATE INDEX CONCURRENTLY` holds the write budget, pass^3) fail at random: three integration tests failed this way on 2026-12-01 with stalls of about 350 ms and no lock involved. This spec splits each probe sample into time spent waiting on a heavyweight lock and the rest, judges the budget on the lock part, and keeps the total as an observation, so host noise alone (CPU and I/O starvation without any heavyweight-lock wait) no longer turns a migration red, while a migration that makes probes wait on locks stays red on any machine.

## Problem
- `probe_stall_ms` is the longest probe latency in the window. It includes lock waits, server CPU queueing, I/O waits (a concurrent index build saturates the disk), client scheduling and network.
- The verdict compares it with the budget. On a 2-vCPU runner building an index over 2M rows, a write probe can take 350 ms without waiting on any lock; the proof says "write stall over budget", which is false as a statement about locking, and the same migration is green on a developer laptop.
- Loosening budgets in tests would hide real regressions; retrying (pass@k) would turn R-AC7 (pass^3) into something weaker than the spec states.

## Scope / Out of scope
In scope: probe sampling of lock waits, two observations per probe series, invariant evaluation on the lock part, an environment-noise observation, the three flaky tests.
Out of scope: I/O impact of migrations as a budgeted invariant (a later, separate invariant, e.g. "probe latency regression"), LWLock and IO wait classification beyond reporting.

## Proposed solution
### What is measured
The metric is **observed heavyweight-lock waiting by the probe backends**, whatever its cause: `wait_event_type = 'Lock'` in `pg_stat_activity` (relation, tuple, transaction id, extension, advisory, object…), with the `wait_event` recorded. It is not proof that the migration caused the wait; the blocker PIDs (`pg_blocking_pids`) seen during the longest wait are recorded as evidence. Not budgeted, and stated under "not checked": LWLock waits (including lock-manager contention), buffer pins, I/O and CPU, client and network delay.

### Sampler
- Each probe connection reports its backend PID at connect and on every reconnect; the sampler keeps a (probe, connection generation, PID) table.
- The sampler connection polls every 5 ms. One poll is one simple-protocol call of four statements, `SELECT clock_timestamp()` (t_before), `SELECT pid, wait_event_type, wait_event, state, query_start FROM pg_stat_activity WHERE pid = ANY(<pids>)`, the ungranted `pg_locks` rows below and `SELECT clock_timestamp()` (t_after): one round trip and one implicit transaction per poll, so each poll reads a fresh snapshot (no activity snapshot shared across polls). It reads, for PIDs in a lock wait, their ungranted rows in `pg_locks` with `waitstart` (the time the backend began waiting for that lock, available from PostgreSQL 14) and `pg_blocking_pids`.
- It starts before the first probe execution that the trial will judge and stops only after every in-flight probe sample has finished (the same widened window `RecordProbeIn` uses), so no judged sample has an unsampled head or tail.
- A poll that does not return a row for a live probe PID, returns a different `query_start` than the probe's current execution, or is later than 3× the interval marks the probe sample's coverage as **incomplete**. Missing data is unknown, never zero.

### Estimator and uncertainty
**What the budget bounds:** the longest single heavyweight-lock wait (episode) of any probe sample, i.e. how long one probe query stayed blocked without interruption. This is what "a migration blocks writes" means. A sample's cumulative lock waiting across several episodes is reported but not budgeted, because short waits between polls cannot be bounded tightly (an exact cumulative bound would equal the whole latency).

For each probe sample, from the polls covering its execution interval:
- an **episode** is identified by (PID, lock target, `waitstart`): two polls belong to the same episode only when they report the same ungranted lock with the same `waitstart`, so leaving a wait and entering another between polls is always two episodes;
- every poll is bracketed: `t_before = clock_timestamp()` is read before the activity and lock reads and `t_after = clock_timestamp()` after them; one poll is one simple-protocol call of four statements (`t_before`, activity, ungranted locks, `t_after`), so it costs one round trip and runs as one implicit transaction (a fresh activity snapshot per poll), and `clock_timestamp()` is wall-clock per call, so the first and last statements bracket the reads; PostgreSQL collects lock data separately from the returned rows, so no single timestamp is taken as the moment of observation;
- per observed episode, **lower bound** = `t_before` of the latest poll that still saw it − its `waitstart` (the wait was certainly still in progress at some instant after `t_before`; time the server reports, never an interpolation); **upper bound** = `t_after` of the first poll that no longer saw it − its `waitstart` (the wait had certainly ended by `t_after`), clipped to the sample's execution interval;
- an episode that no poll saw lies entirely between the moments two consecutive polls read the catalog, which are somewhere inside their brackets: **unseen-episode bound** = the largest (`t_after` of the next poll − `t_before` of the previous poll) inside the sample, where the sample's own start and end count as polls at its boundaries;
- the sample's **longest-episode bounds** are `[max lower, max(max upper, unseen-episode bound)]`; with incomplete coverage the upper bound is the sample's total latency;
- the sample's **cumulative lock wait** (sum of observed lower bounds) is recorded as an observation only.

### Observations
Per probe series (table × read/write) in each trial:
- `probe_lock_wait_ms` (new): the longest-episode lower and upper bounds, maximised over the window's samples, the largest cumulative lock wait of a sample, `poll_ms` (achieved median and max poll interval), `coverage` (complete / incomplete), the `wait_event` and blocker PIDs of the longest wait.
- `probe_stall_ms` (existing, unchanged meaning): longest total latency. Stays in the proof and the renderers.
- `lab_noise_ms` (new, once per trial): p99 probe latency in the warm-up window before the migration starts. It describes the machine, not the migration.

### Verdict (new evaluation mode only)
For `read_stall_budget` / `write_stall_budget`:
- **broken** when any sample's lock-wait **lower** bound exceeds the budget. A proven break is never undone by later gaps, a sampler failure or the final poll.
- **held** when every judged sample's **upper** bound is within the budget (with incomplete coverage the upper bound is the sample's total latency, which a lock wait never exceeds, so held is still proven), there was no sampler failure, and the existing R-AC9/R-AC10 conditions (no probe errors, no gaps, no uncovered slots) hold.
- **unobserved (amber)** otherwise: the upper bound is over the budget and the lower bound is not (with incomplete coverage: the total latency is over the budget), or a sampler failure without a proven break.
- **Timeout (R-AC8, revised):** a sample that hit the statement timeout is broken only if its lock-wait lower bound exceeds the budget; otherwise unobserved. Elapsed statement time is never taken as lock time.
- A total stall over budget without lock waits adds a warning ("probe latency X ms without heavyweight-lock waits; lab noise p99 Y ms") and never changes the verdict.

### Compatibility and contract
- **Evaluation mode is explicit.** The proof gains a required-when-present top-level `evaluation: "lock_wait/v1"`; its absence means the current rule (`total_latency/v1`). `Evaluate` dispatches on it everywhere it reads stall observations: invariant checks, uncited-evidence checks, attack checks that use stalls (ATK-005a/b), coverage rules and the renderers. The mode is chosen by the writer, never inferred from missing lock evidence, and it is covered by the proof digest.
- **Schema.** `proof.v1.json` and `observation.v1.json` document both semantics; the new fields (`evaluation`, `lower_bound_ms`/`upper_bound_ms`, `poll_ms`, `coverage`, `wait_event`, `blockers`) are added as optional properties, required by a conditional schema when `evaluation` is `lock_wait/v1`. An older reader rejects a new proof (`additionalProperties: false`, strict decoding): intended, and documented in `BACKWARD_COMPATIBILITY.md`. A new reader evaluates old proofs with the old rule.
- This is a public contract change: a `needs-human` issue records the maintainer's decision before implementation (AGENTS.md "ask first").
- Engine version bump; existing approvals become stale as on any engine change.

### Implementation notes (PR 1, sampler and estimator)
- **Clocks.** Probe samples are timed on the client, polls and `waitstart` on the server. The estimator bounds the server−client offset from each poll's round trip, keeps the range all polls agree on and widens each sample's interval by it (bounds only get wider). Polls that disagree (a clock step) make the sample incomplete and drop its lower bound.
- **Matching an execution.** An active row whose `query_start` lies outside the sample's widened execution interval makes the sample incomplete; an idle row at the edges of an execution counts as not waiting.
- **Ambiguous polls** (`Lock` without an ungranted `pg_locks` row, or `waitstart` still null) add nothing to the lower bound and do not count as boundary polls for the unseen-episode bound.
- **Polls that count** for gaps, the unseen bound and coverage are those whose `[t_before, t_after]` lies inside the execution interval; polls that only overlap it contribute episodes. A gap is measured between consecutive `t_before`, including from the sample's start and to its end.
- **Incomplete coverage keeps a proven lower bound** (it only raises the upper bound), so a proven break survives a later sampler drop (L-AC3c).

## Invariants and acceptance criteria
- **L-AC1** Given a controlled blocker that holds `ACCESS EXCLUSIVE` on the probed table from the moment a write probe is observed waiting until 300 ms later, Then that sample's lock-wait bounds contain the measured wait and the write invariant is broken (deterministic; replaces wall-clock assumptions). The existing plain-index integration test stays as an empirical check.
- **L-AC2** Given `CREATE INDEX CONCURRENTLY` with a bounded load generator on the lab server (measured CPU and I/O load recorded in the test log), When the trial runs 3 times on fresh clones, Then no run is broken; a run is held or, when the sampler could not keep coverage, unobserved with the reason; and at least one run must contain a sample whose total latency exceeds the budget without lock waits, otherwise the test is reported as not exercising its claim.
- **L-AC3** Given fault injection that drops the sampler (a) before any observation, (b) mid-window, (c) after a proven over-budget lock wait, Then the invariant is (a) unobserved, (b) unobserved, (c) broken.
- **L-AC4** Given a sample whose lock-wait lower bound is under the budget and upper bound over it (straddling, by poll-phase injection), Then unobserved; given several observed episodes in one sample, each under the budget but summing over it, Then the longest-episode bounds are the maxima over the episodes (held), and only the cumulative observation sums their lower bounds.
- **L-AC4c** Given an injected sequence with one 190 ms episode and several 3 ms episodes between polls in the same sample (cumulative 202 ms, budget 200 ms), Then the longest-episode bounds stay under the budget, the cumulative observation equals the observed lower bound of the 190 ms episode (the unseen 3 ms episodes leave no evidence; 202 ms is fixture ground truth only), and the invariant is held; with the poll interval forced over the budget, Then unobserved.
- **L-AC4e** Given consecutive polls bracketed [0, 4] ms and [5, 9] ms reading the catalog at 0 ms and 8 ms, and an unseen 6 ms episode (1–7 ms) with a 5 ms budget, Then the unseen-episode bound is 9 ms and the invariant is unobserved; the fault-injection table varies the read position inside each bracket.
- **L-AC4d** Given an injected poll during which an episode ends between `t_before` and `t_after` (seen absent, budget 200 ms, `t_before` 199 ms, end 201 ms, `t_after` 203 ms after `waitstart`), Then the upper bound is 203 ms and the invariant is unobserved, never held.
- **L-AC4b** Given an injected poll sequence where a probe leaves a lock wait and enters another between two polls (same `query_start`, different `waitstart`), Then they are two episodes and the lower bound counts only server-reported waiting time.
- **L-AC5** Given a probe reconnect mid-window, a PID row missing from a poll, or a stale `query_start`, Then the affected sample's coverage is incomplete and its upper bound is its total latency: held only when that total latency is within the budget, otherwise unobserved.
- **L-AC6** Given historical red, amber and green v1 proofs (frozen fixtures), Then `prove render` gives the same verdicts and output as today.
- **L-AC7** Given an advisory-lock and a relation-extension wait on a probe, Then both are counted as lock waits with their `wait_event`.
- **L-AC8** The sampler tests run on PostgreSQL 14–18 once the CI matrix (#234) exists; until then on 17, stated in the test plan.

## Risks and impact
- Undercounting: a stall caused by an LWLock or buffer pin that a migration really causes (rare for DDL) is no longer budgeted; it remains visible in `probe_stall_ms` and as a warning. Stated under "not checked".
- Sampler load: one extra connection polling every 5 ms; measured in L-AC2's runs and recorded as `poll_ms`.
- Every gallery case (E13) and the e-commerce case study depend on these numbers; their proofs are regenerated once after this lands.

## Test plan
| Criterion | Test | Kind |
|---|---|---|
| L-AC1 | `TestLockWait_ControlledBlockerBreaks` | integration |
| L-AC2 | `TestRehearse_ConcurrentIndexHoldsUnderLoad` (pass^3, replaces the timing-sensitive assertions in `TestRehearse_ConcurrentIndexIsGreenWhenItRecovers`) | integration |
| L-AC3, L-AC4, L-AC4b, L-AC4c, L-AC4d, L-AC4e, L-AC5 | `TestLockSampler_FaultInjection` table test with an injected poll source | unit |
| L-AC6 | `TestVerdict_FrozenV1Proofs` through `prove render` | unit |
| L-AC7 | `TestLockWait_AdvisoryAndExtension` | integration |

## What this does not prove
- That a migration has no I/O impact on production: total latency is an observation, not a budget.
- Lock waits shorter than the sampler resolution.

## Changelog
- 2026-12-03: ATK-005b decides on the per-sample lock-wait bounds of its in-window samples (#289); a start delay over two intervals is a coverage gap there too.
- 2026-12-02: Verdict refinement: held follows from the conservative upper bound, which incomplete coverage already sets to the sample's total latency; incomplete coverage is unobserved only when that total is over the budget. Motivation: `TestSecrets_NeverLeak` went amber on 21–23 ms client scheduling gaps of the sampler inside 40 ms probe samples, whose lock wait cannot exceed 40 ms. The 3x gap rule is unchanged.
- 2026-12-02: PR 3: one sampler poll is one simple-protocol call of four statements (one round trip, one implicit transaction) instead of four round trips; the server bracket shrank from a median of about 1.5 ms (max about 6 ms) to about 0.6 ms (max about 3 ms) on the local lab. The 3x gap rule is unchanged.
- 2026-12-01: implementation notes from PR 1 (clock offset, execution matching, ambiguous polls, polls that count).
- 2026-12-01: draft.
- 2026-12-01: PR review: the unseen-episode bound spans from the previous poll's `t_before` to the next poll's `t_after` (L-AC4e).
- 2026-12-01: PR review: polls bracketed by `t_before`/`t_after`, each bound uses its conservative endpoint (L-AC4d).
- 2026-12-01: PR review: L-AC4 and L-AC4c assert maxima for the budget and observed lower bounds for the cumulative value.
- 2026-12-01: PR review: the budget bounds the longest single lock-wait episode; unseen episodes are bounded by the poll interval; cumulative waiting is an observation (L-AC4c).
- 2026-12-01: PR review: episodes identified by `pg_locks.waitstart`; the lower bound uses server-reported wait start, not poll interpolation (L-AC4b).
- 2026-12-01: round 1 review by the other model family (`reviews/2026-12-01-lock-attributed-stalls-round1.md`): explicit evaluation mode, lower/upper bounds with three outcomes, coverage tracking, sampler lifetime, timeout rule, metric defined as observed lock waiting, deterministic tests, contract issue.
