# Rehearsal: lab clone, synthetic workload, performance and correctness trials
Status: draft
Date: 2026-11-28   Issue: #17, #18, #19, #16   Related: `2026-11-28-attacks-core.md`, `schema/`   Extends: —   Supersedes: —

## TLDR
A rehearsal runs a change request's migration on a fresh clone of the lab template, twice: a **performance trial** under a declared synthetic workload with read and write probes per hot table, and a **correctness trial** on a fixed fixture with row counts and checksums before and after. Every result is a numbered observation. Invariant status is computed by code from observations. A missing, failed or timed-out observation can never make an invariant `held`.

## Problem
Lint finds known hazards in text, but it cannot say how long writers or readers actually wait, or whether data survived. Teams need measured evidence of the stall each table experiences and of the data before and after, produced the same way every time, and honest about what it could not measure.

## Scope / Out of scope
In scope:
- Cloning the prepared lab template (`golden`), one clone at a time, with a lease and guaranteed cleanup.
- Synthetic, declared workload from `lab/workload.yaml`.
- Performance trial: read and write probes per hot table, sampler for attribution.
- Correctness trial: fixed fixture, row counts and all-column checksums of touched tables.
- Executing migrations exactly as authored, including `-- pgairlock:no-transaction` files.
- Mapping each statement to operation, lock and required invariants (table below).

Out of scope (v0.1):
- Cloning arbitrary or production databases; replaying production traffic; reading `pg_stat_statements`.
- Masking or subsetting data.
- Calibrated budgets: every number marked **placeholder** is set by the measurement spike and recorded in the manifest.

## Proposed solution

### Clone (`pkg/engine/clone`)
1. `pgairlock lab init` builds `golden` from the seeded generator, then runs `ALTER DATABASE golden IS_TEMPLATE true ALLOW_CONNECTIONS false`.
2. Before cloning, the engine verifies the source is the registered lab template: connection kind `lab_golden`, `pg_database.datistemplate = true` and `datallowconn = false`. Any other source fails with `source_not_lab_template`. The engine never calls `pg_terminate_backend` (or `DROP DATABASE … WITH (FORCE)`) on a source database.
3. A lease row in the state database grants one clone at a time per lab server. A second rehearsal waits for the lease (bounded by `lease_wait_timeout`, placeholder 10 min, then `environment_error`, exit 5). The lease has a heartbeat; an expired lease may be taken over.
   - **Fencing**: every grant (first acquisition or takeover) assigns a new `fencing_token` from a monotonically increasing sequence. The holder passes its token to every clone operation (create, apply settings, run migration, start trial, attack, drop, heartbeat). Each operation first runs, in the state database, `UPDATE clone_leases SET heartbeat_at=now() WHERE server=$1 AND fencing_token=$2 AND expires_at>now()`; 0 rows → the operation is refused with `lease_lost` and the worker stops without touching any database.
   - **Takeover**: a new holder may take an expired lease only after reconciling it: it drops the previous holder's recorded clone (`DROP DATABASE … WITH (FORCE)`, allowed because the clone is ours and recorded in the lease) and confirms it no longer exists in `pg_database`. Only then is the new `fencing_token` written and ownership granted. A stale holder that resumes later fails its next fenced check and cannot act on the new clone.
4. The clone is created from database `postgres` with a dedicated credential holding only `CREATEDB` (`pgairlock_clone`): `CREATE DATABASE pgairlock_clone_<cr>_<n> TEMPLATE golden STRATEGY FILE_COPY`. Then clone settings and grants are applied (`pgairlock_rehearse` owns the clone; optional `log_lock_waits=on`, `deadlock_timeout=10ms`). Clone creation time is recorded as an observation.
5. Cleanup runs on success, failure and interrupt (signal handler), and dropping is limited to names with the `pgairlock_clone_` prefix that are recorded in the lease table. On startup, abandoned clones from expired leases are dropped.
6. Cloning and measuring are serialized, because the `FILE_COPY` checkpoint disturbs measurement.

### Workload (`pkg/engine/workload`)
`lab/workload.yaml` declares parameterized query templates: SQL with placeholders, a parameter generator, a weight; plus `seed`, `offered_qps`, `concurrency` and the list of hot tables. The proof records seed, mix, offered and completed QPS, and concurrency, and always lists `not_checked: "real production traffic distribution (synthetic workload)"`. Under-delivery (completed < offered) is a warning, never a color change.

### Performance trial (`pkg/engine/probe`, `pkg/engine/rehearse`)
- For each hot table the engine opens **two dedicated connections**: a **read probe** (`SELECT` by primary key of a sentinel row, ACCESS SHARE) and a **write probe** (`BEGIN; UPDATE` of the sentinel row`; ROLLBACK`, ROW EXCLUSIVE). Probe connections are never shared with the workload.
- Probes are scheduled every **10 ms**. Probe *i* has `scheduled_at = t0 + i·10 ms`. Each sample records `scheduled_at`, `started_at`, `finished_at`, outcome.
- **Stall** of a sample = `finished_at − scheduled_at` (measured from the scheduled time so waiting probes cannot hide queued slots).
- Probe `statement_timeout` is **60 s**. A timed-out sample records `value = 60000`, `lower_bound: true`.
- A **gap** is a slot whose start lag (`started_at − max(scheduled_at, previous finished_at)`) exceeds `gap_tolerance_ms` (placeholder 5 ms), or a 10 ms slot inside the migration window with no sample. Gaps are recorded as `probe_gap` observations.
- Probing runs from a warm-up window before the migration (placeholder 2 s) to a settle window after it (placeholder 1 s).
- **Sampler** (attribution only, never verdict): `pg_stat_activity` every 10 ms, `pg_blocking_pids()` only for waiting backends. No frequent `pg_locks` queries.
- Invariant `write_stall_budget.<table>` / `read_stall_budget.<table>` (budget per table from `lock_budgets`, default placeholder 200 ms):

| Observations for the table and probe kind | Status |
|---|---|
| any stall `> budget` (including any `lower_bound: true` sample, since 60 s exceeds every budget) | `broken` |
| no stall over budget, but any `probe_error`, `probe_gap`, or missing coverage of the migration window | `amber` (incomplete) |
| every slot covered, every sample ok, max stall `≤ budget` | `held` |

### Correctness trial (`pkg/engine/rehearse`)
- Separate fresh clone, fixed fixture (`fixture_seed`), **no workload**.
- For every table touched by the plan, in autocommit, **before** and **after** the migration: `count(*)` and a checksum over **all columns**, rows ordered by primary key (or by all columns when there is none), each row encoded as `row(t.*)::text` so that NULL and empty string differ. Columns are matched by `attnum`, so a rename does not count as a data change.
- **Declared expected transformations** (in the change request, part of the manifest): `row_count_delta {table, delta}` and `column_changed {table, column}` (column excluded from equality, e.g. a backfill). Nothing else is excused.
- Invariants per touched table: `rows_preserved.<table>` (count equal, or equal to the declared delta) and `data_preserved.<table>` (checksum equal over columns present before and after and not declared changed). A failed checksum query is `amber`, never `held`.

### Migration execution (`pkg/engine/rehearse`)
- The engine runs the migration **exactly as authored**: it does not inject `lock_timeout`, `statement_timeout`, `SET` commands or rewrite statements.
- A transactional file (default) is sent as one simple-protocol batch inside `BEGIN … COMMIT`.
- A file whose first line is `-- pgairlock:no-transaction` is split by the parser into statements, each executed in autocommit, in order (required for `CREATE INDEX CONCURRENTLY`).
- Any statement error records `migration_failed` with SQLSTATE and statement number; the proof verdict is `red`.

### Operation, lock and required invariants (`pkg/engine/plan`)
| Operation | Lock | Required |
|---|---|---|
| `CREATE INDEX` (plain) | SHARE (blocks writes) | `write_stall_budget`, ATK-005b |
| `CREATE INDEX CONCURRENTLY` | SHARE UPDATE EXCLUSIVE | `write_stall_budget`, ATK-003, non-transactional file |
| `ADD COLUMN` (nullable or constant default) | ACCESS EXCLUSIVE (short) | `read_stall_budget`, `write_stall_budget`, ATK-005a |
| `ADD COLUMN … NOT NULL` without default, `SET NOT NULL` | ACCESS EXCLUSIVE (+ scan) | as above + ATK-001 (old application INSERT) |
| `ADD CONSTRAINT … CHECK` without `NOT VALID` | ACCESS EXCLUSIVE on the table (+ full scan; blocks reads and writes) | `read_stall_budget`, `write_stall_budget`, ATK-005a |
| `ADD CONSTRAINT … CHECK … NOT VALID` | ACCESS EXCLUSIVE on the table (short, no scan) | `read_stall_budget`, `write_stall_budget`, ATK-005a |
| `ADD CONSTRAINT … FOREIGN KEY` without `NOT VALID` | SHARE ROW EXCLUSIVE on both tables (+ scan; blocks writes, not reads) | `write_stall_budget` of both tables |
| `ADD CONSTRAINT … FOREIGN KEY … NOT VALID` | SHARE ROW EXCLUSIVE on both tables (short, no scan) | `write_stall_budget` of both tables |
| `VALIDATE CONSTRAINT` (CHECK or FK) | SHARE UPDATE EXCLUSIVE on the table; FK also ROW SHARE on the referenced table | `read_stall_budget`, `write_stall_budget` of the table (both tables for FK) |
| `RENAME`, `DROP COLUMN/TABLE`, type change | ACCESS EXCLUSIVE (type change may rewrite) | one-way: ATK-001, ATK-004, or DBA exception |
| unknown to the parser | — | proof is `amber` |

Every statement of every touched table also requires `rows_preserved` and `data_preserved`. ATK-003 is P1: until it ships, its absence makes a CIC change `amber`, never `green`.

## Contracts (schemas, API, CLI, MCP)
- `schema/proof.json`: `trials[]` (`kind: performance|correctness`, `clone`, `workload_sha`, `offered_qps`, `completed_qps`, `fixture_seed`, `observation_ids`), `observations[]` (`id`, `type`, `probe`, `subject`, `value`, `lower_bound`, `scheduled_at`, `started_at`, `sha`), `invariants[]` (`id`, `required`, `budget_ms`, `status: held|broken|amber`, `evidence`).
- Observation types introduced: `clone_created_ms`, `probe_stall_ms`, `probe_error`, `probe_gap`, `workload_stats`, `row_count`, `table_checksum`, `migration_statement`, `migration_failed`, `sampler_wait` (attribution).
- CLI: `pgairlock lab init`, `pgairlock rehearse <cr> [--json]`; exit 0 green, 1 red, 3 amber, 5 environment error.
- Error codes: `source_not_lab_template`, `lease_timeout`, `lease_lost`, `migration_failed`.
- Manifest adds: workload sha, QPS, concurrency, fixture seed, budgets, `gap_tolerance_ms`, `server_version_num`, engine version.

## Data model
- `clone_leases(server, holder_run, fencing_token bigint, clone_name, acquired_at, heartbeat_at, expires_at)`; `fencing_token` from a sequence, never reused.
- `observations(run_id, id, type, subject, value, lower_bound, scheduled_at, started_at, sha, json)`.
- `lock_budgets(project, table, read_ms, write_ms)`.

## Invariants and acceptance criteria
Clone
- **R-AC1** Given `golden` prepared by `lab init`, When a rehearsal starts, Then a clone `pgairlock_clone_<cr>_<n>` is created via `TEMPLATE golden` from database `postgres`, and `clone_created_ms` is an observation.
- **R-AC2** (invariant) Given a rehearsal that ends with success, an error, or SIGINT, When the server is inspected, Then the clone no longer exists.
- **R-AC3** Given two rehearsals started at the same time, When the second requests a clone, Then it waits for the lease and starts only after the first released it; at no moment do two clones exist.
- **R-AC3b** (negative, invariant) Given worker W1 holding the lease with token 7 and paused until the lease expires, When W2 takes over, Then W1's clone is dropped before W2 receives token 8; When W1 resumes and attempts any clone operation, Then it is refused with `lease_lost`, W2's clone is untouched, and W1 drops nothing.
- **R-AC4** Given an abandoned clone with an expired lease, When pgairlock starts, Then the clone is dropped; a clone with a live lease is not touched.
- **R-AC5** (negative) Given a source that is not the registered lab template (a regular database, or a template that allows connections), When cloning is requested, Then the call fails with `source_not_lab_template`, no database is created, and no backend on the source is terminated.

Performance trial
- **R-AC6** (invariant) Given a plain `CREATE INDEX` on a hot table under the declared workload, When the performance trial runs, Then the write probe records a stall above the write budget, `write_stall_budget.<table>` is `broken` citing those observations, and the read probe stays within the read budget.
- **R-AC7** Given the same index as `CREATE INDEX CONCURRENTLY` in a `-- pgairlock:no-transaction` file, When the trial runs 3 times on fresh clones in CI, Then the write stall is within budget every time (pass^3).
- **R-AC8** (negative) Given a probe sample that hit the 60 s timeout, When the verdict is computed, Then the observation has `lower_bound: true` and the invariant is `broken`, never `held`.
- **R-AC9** (negative) Given a probe error (connection reset, unexpected SQLSTATE) and no stall over budget, When the verdict is computed, Then the invariant is `amber` and the error is an observation; it is never treated as a short stall.
- **R-AC10** (negative) Given a scheduling gap or an uncovered slot in the migration window, When the verdict is computed, Then the invariant is `amber` (or `broken` if another sample is over budget), never `held`.
- **R-AC11** Given `ADD CONSTRAINT … FOREIGN KEY` from `orders` to `users`, When the trial runs, Then both tables are probed and both `write_stall_budget` invariants are required.
- **R-AC11b** Given `ADD CONSTRAINT … CHECK` without `NOT VALID` on a hot table under load, When the trial runs, Then read and write probes both stall during the scan, and `read_stall_budget`, `write_stall_budget` and ATK-005a are required; the `NOT VALID` + `VALIDATE` variant is planned with the weaker locks of its rows.
- **R-AC12** Given any finished performance trial, When the proof is built, Then it records seed, mix, offered and completed QPS and concurrency, and `not_checked` lists the synthetic-workload limitation.

Correctness trial
- **R-AC13** Given touched tables, When the correctness trial runs on its own fresh clone without workload, Then each table has before and after `row_count` and `table_checksum` observations computed in autocommit with stable order and NULL handling.
- **R-AC14** Given a migration with a declared `column_changed` backfill, When data is compared, Then the declared column is excluded and all other columns must match.
- **R-AC15** (negative, invariant) Given a backfill that deletes rows without a declared delta, When the trial runs, Then `rows_preserved.<table>` is `broken`.
- **R-AC16** (negative) Given an undeclared change to a column value, When data is compared, Then `data_preserved.<table>` is `broken`.

Execution and plan
- **R-AC17** (invariant) Given any migration, When it is executed, Then the statements sent to the server are byte-identical to the file (plus `BEGIN`/`COMMIT` for transactional files); no `SET` is injected.
- **R-AC18** Given a `-- pgairlock:no-transaction` file with `CREATE INDEX CONCURRENTLY`, When it is executed, Then each statement runs in autocommit and succeeds; the same statement in a transactional file records `migration_failed` (SQLSTATE 25001) and the verdict is `red`.
- **R-AC19** Given each row of the operation table, When the plan is generated, Then the operation, lock and required invariants match the table; a statement unknown to the parser makes the proof `amber`.

## Risks and impact
- Measurement noise on a laptop or CI runner: mitigated by serialization, dedicated probe connections, pass^3 and spike-calibrated budgets. False `held` is the critical failure; false `amber` is acceptable.
- Clone leaks fill the disk: cleanup on every exit path plus startup sweep.
- Checksums on large tables are slow: correctness uses the small fixed fixture only.

## Test plan
RED first for every row. Unit tests run without a database; integration tests use `-tags integration` and fresh clones.

| Criterion | Test | Layer |
|---|---|---|
| R-AC1, R-AC2, R-AC4 | `TestClone_CreateAndCleanup`, `TestClone_CleanupOnSignal`, `TestClone_StartupSweep` (`pkg/engine/clone`) | integration |
| R-AC3 | `TestClone_LeaseSerializes` | integration |
| R-AC3b | `TestClone_LeaseExpiryOldWorkerRefused` (pause W1 past expiry, W2 takes over, resume W1) | integration |
| R-AC5 | `TestClone_RefusesNonTemplateSource` (a session held open on the source is still alive afterwards; no new database exists) | integration |
| R-AC6, R-AC7 | `TestRehearse_PlainIndexBreaksWriteStall`, `TestRehearse_ConcurrentIndexHolds` (pass^3 in CI) (`pkg/engine/rehearse`) | integration |
| R-AC8–R-AC10 | `TestStallVerdict_*` table test: timeout, error, gap, uncovered slot, all-ok (`pkg/engine/probe`) | unit |
| R-AC11, R-AC11b | `TestRehearse_ForeignKeyProbesBothTables`, `TestRehearse_CheckConstraintBlocksReadsAndWrites` | integration |
| R-AC12 | `TestProof_WorkloadRecordedAndNotChecked` | unit |
| R-AC13–R-AC16 | `TestCorrectness_ChecksumStableAndNullSafe`, `TestCorrectness_DeclaredBackfill`, `TestCorrectness_LostRowsBreaks`, `TestCorrectness_UndeclaredChangeBreaks` | integration |
| R-AC17, R-AC18 | `TestExecute_NoInjection` (statement log on clone), `TestExecute_NoTransactionHeader` | integration |
| R-AC19 | `TestPlan_OperationTable` (one case per row, plus unknown) (`pkg/engine/plan`) | unit |

## What this does not prove
Evidence from this workload on this clone: not production traffic, data volume, vacuum state, replication lag or timing. Objects outside the comparison model are listed in `not_checked`.

## Changelog
- 2026-11-28: first draft.
- 2026-11-28: review round 1: lease fencing token and takeover reconciliation; CHECK, FK, NOT VALID and VALIDATE rows split with their locks.
