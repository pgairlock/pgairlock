# Measurement spike: report (2026-11-28)

Question: can per-table read and write probes on a fresh template clone tell a dangerous migration from a safe one, clearly enough to compute a verdict from the numbers?

**Answer: yes, on this lab.** The dangerous and safe variants differ by two orders of magnitude, every run, with no probe errors and no sampling gaps. The only stall on an unaffected probe that reached 100 ms happened once, on the first run after the template was generated.

## Setup
- Postgres 17.12 in Docker (`pgairlock-lab`, Docker Desktop VM: 6 CPUs, 7.7 GiB; `shared_buffers=1GB`, `log_lock_waits=on`, `deadlock_timeout=10ms`) on an Apple M4 laptop. The contract prefers native Postgres for the spike; this task used the Docker lab, see "Noise".
- Template `pgairlock_golden`: `labgen -rows 2000000 -seed 42` (50,000 customers, 2,000,000 interactions, 323 MB, generated in 9.8 s). A second template `pgairlock_golden_5m` with `-rows 5000000` (generated in 29.1 s).
- Probes: per table one READ (`SELECT 1 … WHERE id = 0`) and one WRITE (`BEGIN; UPDATE … SET col = col WHERE id = 0; ROLLBACK`) on dedicated connections, every 10 ms, `statement_timeout` 60 s. Stall = the longest single probe sample in a run.
- Each run: a fresh `CREATE DATABASE … TEMPLATE … STRATEGY FILE_COPY` clone, 500 ms of probe baseline, the migration exactly as written (no injected `lock_timeout`), 500 ms tail, drop clone. 3 runs per scenario.
- Convoys (S3, S4) are synchronized on `pg_stat_activity.wait_event_type = 'Lock'` of the migration backend. The wait was seen in 12 of 12 runs, 0.5–3.6 ms after the DDL was sent. The only timed sleep is the 5 s hold of session H, which is the stimulus itself.
- Raw results: `results-2m.json`, `results-5m.json`. Command: `go run ./lab/cmd/spike -runs 3 -out <file> [-template pgairlock_golden_5m]`.

## Results: 2,000,000 rows (median / max of 3 runs, ms)

| Scenario | DDL result | DDL ms | Read stall CI | Write stall CI | Read stall C | Write stall C | Clone ms |
|---|---|---|---|---|---|---|---|
| S1 `CREATE INDEX` | ok ×3 | 818 / 1969 | 5 / 86 | **813 / 1965** | 4 / 86 | 4 / 106 | 204 / 462 |
| S2 `CREATE INDEX CONCURRENTLY` | ok ×3 | 1224 / 1522 | 4 / 5 | **4 / 5** | 4 / 5 | 3 / 5 | 298 / 303 |
| S3 convoy, no `lock_timeout` | ok ×3 | 5002 / 5004 | **4993 / 4999** | **4993 / 4999** | 3 / 7 | 3 / 8 | 337 / 502 |
| S4 convoy, `lock_timeout 100ms` | 55P03 ×3 | 103 / 103 | **101 / 102** | **101 / 102** | 2 / 15 | 2 / 15 | 205 / 216 |
| S5a FK, validating | ok ×3 | 150 / 155 | 2 / 3 | **145 / 149** | 2 / 3 | **145 / 149** | 198 / 217 |
| S5b FK `NOT VALID` + `VALIDATE` | ok ×3 | 153 / 157 | 2 / 2 | **3 / 4** | 2 / 3 | **3 / 4** | 203 / 217 |

CI = `customer_interactions`, C = `customers`. Wall time per run (clone + probes + migration, drop excluded): S1 2022 / 3543, S2 2560 / 2858, S3 6390 / 6588, S4 6242 / 6250, S5a 1378 / 1392, S5b 1380 / 1399. Probe errors: 0. Sampling gaps: 0 (19,107 samples).

A rerun of S1 and S2 (3 runs each, not in the JSON) gave S1 write stall 550 / 654 / 705 ms with unaffected probes ≤ 2.7 ms, and S2 all probes ≤ 3.4 ms. The 86–106 ms values in S1 were not reproduced.

## Results: 5,000,000 rows (median / max of 3 runs, ms)

| Scenario | DDL result | DDL ms | Read stall CI | Write stall CI | Read stall C | Write stall C | Clone ms |
|---|---|---|---|---|---|---|---|
| S1 `CREATE INDEX` | ok ×3 | 2421 / 3488 | 2 / 2 | **2420 / 3478** | 2 / 3 | 2 / 3 | 643 / 2860 |
| S2 `CREATE INDEX CONCURRENTLY` | ok ×3 | 3664 / 3859 | 2 / 3 | **2 / 4** | 2 / 2 | 2 / 2 | 638 / 774 |
| S3 convoy, no `lock_timeout` | ok ×3 | 5003 / 5004 | **5000 / 5003** | **5000 / 5003** | 3 / 3 | 3 / 3 | 478 / 577 |
| S4 convoy, `lock_timeout 100ms` | 55P03 ×3 | 103 / 104 | **101 / 102** | **101 / 102** | 2 / 3 | 2 / 3 | 474 / 492 |
| S5a FK, validating | ok ×3 | 436 / 455 | 2 / 2 | **435 / 454** | 2 / 2 | **435 / 454** | 439 / 452 |
| S5b FK `NOT VALID` + `VALIDATE` | ok ×3 | 474 / 503 | 2 / 3 | **3 / 3** | 2 / 3 | **3 / 3** | 472 / 514 |

Wall time per run: S1 4093 / 7392, S2 5258 / 5667, S3 6517 / 6620, S4 6503 / 6528, S5a 1902 / 1933, S5b 1974 / 2042. Probe errors: 0. Sampling gaps: 0 (23,921 samples).

## Does the measurement separate the scenarios?
- **S1 vs S2: yes.** The write stall on `customer_interactions` is 550–1965 ms (2M) and 2323–3478 ms (5M) for a plain `CREATE INDEX`, and at most 5 ms for `CONCURRENTLY`. The smallest S1 value is more than 100× the largest S2 value. Read probes are not blocked in either case (SHARE does not conflict with ACCESS SHARE), as expected.
- **S3 vs S4: yes.** Without `lock_timeout`, the queued ACCESS EXCLUSIVE request stalls reads and writes on `customer_interactions` for the whole hold (4992–5003 ms). With `lock_timeout = '100ms'`, the DDL fails with SQLSTATE 55P03 in all 6 runs and the stall is capped at 91–102 ms. `customers` is not affected in either.
- **S5a vs S5b: yes, on both tables.** The validating FK takes SHARE ROW EXCLUSIVE on both tables: writes stall on both for the length of the validation scan (134–149 ms at 2M, 426–454 ms at 5M); reads are not blocked. `NOT VALID` + `VALIDATE` keeps write stalls at ≤ 4 ms on both tables, while `VALIDATE` itself takes as long as the validating add.
- Stalls scale with table size where they come from a scan or build (S1, S5a) and match the hold or the `lock_timeout` where they come from a queue (S3, S4). This is the behavior the invariants need.

## Recommended default budgets
- Noise floor of probes not blocked by the migration: median 2.6 ms (2M) and 2.1 ms (5M), usually ≤ 8 ms. Worst values: 15 ms (once, S4 2M) and 86–106 ms (once, S1 2M run 1, all four probes at the same time; see Noise).
- **`read_stall_budget` = 200 ms and `write_stall_budget` = 200 ms per hot table** as the v0.1 default. That is about 2× the worst noise seen and about 13× the usual worst case. `lock_timeout = 100ms` (S4) passes with a 2× margin, and plain `CREATE INDEX` on ≥ 2M rows fails with a ≥ 2.7× margin.
- A suggested `lock_timeout` for authors is ≤ budget/5 = 40 ms (contract 4.7). This spike measured 100 ms, which gives a stall of about `lock_timeout` + 1–3 ms.
- **Caveat: a budget alone does not catch S5a on this fixture.** At 2M rows the validating FK stalls writes for 145 ms, which is under 200 ms (green); at 5M it is 435 ms (red). The verdict depends on fixture size, so lint rule PGA002 (FK without `NOT VALID`) is still needed, and the Proof should state the fixture row count.
- With a much lower budget than 200 ms, a stall within 2× of the noise floor of the same run should be treated as "inconclusive / amber". With 200 ms this did not happen in any run.

## Noise (Docker VM)
- 0 sampling gaps in 43,028 samples: the client-side scheduler never fell more than 20 ms behind. Probe round trip is 1–3 ms through the Docker port forward.
- **One cluster-wide pause:** in S1 run 1 at 2M (the first clone after `labgen`), all four probes, including those on `customers`, which the migration does not touch, saw 86–106 ms single samples at once. No gaps were recorded, so the pause was on the server or VM side (likely I/O while the cold, just-written template was read for the first index build), not in the probe client. It did not recur in 5 later S1 runs at 2M or 3 at 5M.
- **The first clone after generating a template is slow:** 2860 ms vs about 470 ms at 5M, and 462 ms vs about 200 ms at 2M. FILE_COPY forces a checkpoint, and right after `labgen` there are dirty buffers to flush. This supports the contract rule that cloning and measurement are serialized, and suggests running a throw-away checkpoint (or the first clone) before the first measured rehearsal.
- DDL durations vary by up to 3× between runs (S1 2M: 664–1969 ms). Stalls follow the DDL time, so for scan-bound operations a single run is not a stable number; the verdict should use the max of the runs, and the margin above holds even for the fastest S1 run.

## Clone creation time
- 2M rows (323 MB): median 204–337 ms per scenario, max 502 ms (462 ms on the first clone after generation).
- 5M rows: median 439–643 ms, max 2860 ms (first clone after generation).
- The full engine path per scenario (clone + probes + migration, drop excluded) is 1.4–6.6 s, and the 5 s convoy hold dominates S3 and S4.

## What did NOT work or is not covered
- Native Postgres (the contract's preferred spike target) was not measured. Numbers are from the Docker VM only.
- No background workload ran during the spike. Probes are the only traffic, so these are stalls of a single probe session, not of a production-like mix (that is the workload track, contract 4.4).
- The `pg_stat_activity` sampler (attribution) was not built. Convoy synchronization uses a direct `pg_stat_activity` poll for the migration PID only.
- A stall is the duration of one probe sample. A stall shorter than about 10 ms can fall between samples. Single-sample resolution is about 1–3 ms.
- In this worktree the pre-commit gitleaks run (Docker image) scanned 0 commits, because the container could not resolve the worktree's `.git` file (`fatal: not a git repository`). The hook does not fail, so the secret scan was effectively skipped locally; CI still runs gitleaks.
- The pgx version is v5.13.0 (`go mod tidy` picked the latest), while the contract lists v5.11.
- The integration tests use a shared template `pgairlock_golden_it` and must run with `-p 1` (as CI does): they share the cluster-wide clone lease.
