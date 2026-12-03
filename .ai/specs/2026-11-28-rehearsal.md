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
3. A lease row in the state database grants one clone at a time per lab server. A second rehearsal waits for the lease (bounded by `lease_wait_timeout`, placeholder 10 min, then `environment_error`, exit 5). The lease has a heartbeat that runs **during** every lab operation; a lease may be taken over only after it has expired, that is, only after its holder stopped heartbeating.
   - **State**: one row per lab server, `clone_leases(server, fencing_token, holder_run, clone_name, pending_drop, heartbeat_at, expires_at)`. TTL `lease_ttl` (placeholder 30 s). `takeover_wait` (placeholder 60 s) is how long a waiter blocks on the advisory lock before it checks for a stale holder; it is never a reason by itself to take over.
   - **Connections**: each worker uses (a) one dedicated *lock connection* to the state database, used only for the advisory lock, validation and heartbeats, and (b) a *lab connection* to the clone server's `postgres` database (and to its clone) in autocommit (never inside a transaction block, because `CREATE DATABASE`, `DROP DATABASE` and `CREATE INDEX CONCURRENTLY` cannot run in one). A taker that must cancel a stale holder uses a **second connection** of its own (an *admin connection*, below), never its lock connection.
   - **Lab operation protocol (normative; every create, settings change, migration step, trial step, attack step and drop)**:
     1. Take the session-level advisory lock `pg_advisory_lock(lease_key(server))` on the lock connection. It is held for the whole lab operation, across the short transactions below, not per transaction.
     2. Validate in a short committed state transaction: `SELECT … FROM clone_leases WHERE server=$1 FOR SHARE` and check `fencing_token=$mine AND expires_at>now()`; commit. Mismatch → release the advisory lock, `lease_lost`.
     3. Run the operation on the lab connection. **While it runs**, a heartbeat goroutine on the lock connection fires every `lease_ttl/3`: in a short committed state transaction, `UPDATE clone_leases SET heartbeat_at=now(), expires_at=now()+ttl WHERE server=$1 AND fencing_token=$mine`; commit. The advisory lock stays held between these transactions (it is session-level). A heartbeat that matches 0 rows, or a lock connection that fails, means the lease is lost: the worker cancels its own lab statement, discards the step's result and returns `lease_lost`.
     4. After the operation, one final heartbeat (same statement); 0 rows → `lease_lost`; the step's result is discarded.
     5. Release the advisory lock (`pg_advisory_unlock`). Release is on **every exit path**: success, `lease_lost`, error, panic and signal (a deferred unlock; if the lock connection is unusable, it is closed, which releases the session lock).
     A live holder therefore keeps `expires_at` in the future for the whole duration of any step, however long (a plain `CREATE INDEX`, a `FILE_COPY` clone, an attack). Long operations (a trial) are a sequence of such steps; each re-validates. Lock order in this path and in takeover is the same: **advisory lock first, then the lease row**, so they cannot deadlock.
   - **Acquire / takeover**:
     1. The taker calls `pg_advisory_lock(lease_key(server))` on its lock connection. If the lock is free, it proceeds to step 4.
     2. If it is still blocked after `takeover_wait`, the taker reads the lease row from its **admin connection** (a second state-database connection, autocommit). If `expires_at > now()`, the holder is alive and heartbeating: the taker keeps waiting (bounded by `lease_wait_timeout`) and touches nothing. A live holder is never fenced out, however long its step runs.
     3. Only if `expires_at <= now()` (the holder stopped heartbeating), the taker, from the admin connection, cancels the stale holder's lab backends (`pg_cancel_backend`, then `pg_terminate_backend` if they remain after a grace period, placeholder 5 s) connected to the recorded clone (`clone_name` / `pending_drop`), and terminates the stale holder's lock-connection backend (found in `pg_locks` for the advisory key). It then waits until none of the old holder's lab backends is present in `pg_stat_activity` for that clone and its lock backend is gone; until then it does nothing else. Its own lock connection then obtains the advisory lock.
     4. With the advisory lock held, in one committed statement: `UPDATE clone_leases SET fencing_token=nextval('lease_fence'), holder_run=$me, pending_drop=clone_name, clone_name=NULL, heartbeat_at=now(), expires_at=now()+ttl WHERE server=$1 AND fencing_token=$observed AND (holder_run IS NULL OR expires_at<=now()) RETURNING fencing_token, pending_drop`. Zero rows → it lost the race (or the holder recovered and heartbeated): release the advisory lock, `lease_lost`, touch nothing. Exactly one racer can win, because the predicate names the token it observed.
   - **Winner only, under its token**: drops `pending_drop` with `DROP DATABASE … WITH (FORCE)` (only names with the `pgairlock_clone_` prefix), confirms it is absent from `pg_database`, clears `pending_drop`, records the intended `clone_name` *before* `CREATE DATABASE`, then creates the clone. A crash at any point leaves `pending_drop` or `clone_name` recorded for the startup sweep.
   - A worker paused between validation and execution cannot act after a takeover: while paused it either keeps heartbeating (then the lease never expires and no takeover happens), or it stops heartbeating, its lease expires, its backends and lock connection are terminated by the taker, and its next validation or heartbeat fails with `lease_lost`.
4. The clone is created from database `postgres` with a dedicated credential holding only `CREATEDB` (`pgairlock_clone`): `CREATE DATABASE pgairlock_clone_<cr>_<n> TEMPLATE golden STRATEGY FILE_COPY` (without the STRATEGY clause on PostgreSQL 14, which has no such option and always copies files). Then clone settings and grants are applied (`pgairlock_rehearse` owns the clone; optional `log_lock_waits=on`, `deadlock_timeout=10ms`). See "Migration role" below for the privileges of `pgairlock_rehearse`. Clone creation time is recorded as an observation.
5. Cleanup runs on success, failure and interrupt (signal handler), and dropping is limited to names with the `pgairlock_clone_` prefix that are recorded in the lease table (`clone_name` or `pending_drop`). On startup, abandoned clones from expired leases and any recorded `pending_drop` are dropped (under the protocol above).
6. Cloning and measuring are serialized, because the `FILE_COPY` checkpoint disturbs measurement.

### Workload (`pkg/engine/workload`)
`lab/workload.yaml` declares parameterized query templates: SQL with placeholders, a parameter generator, a weight; plus `seed`, `offered_qps`, `concurrency` and the list of hot tables. The proof records seed, mix, offered and completed QPS, and concurrency, and always lists `not_checked: "real production traffic distribution (synthetic workload)"`. Under-delivery (completed < offered) is a warning, never a color change.

### Performance trial (`pkg/engine/probe`, `pkg/engine/rehearse`)
- For each hot table the engine opens **two dedicated connections**: a **read probe** (`SELECT` by primary key of a sentinel row, ACCESS SHARE) and a **write probe** (`BEGIN; UPDATE` of the sentinel row`; ROLLBACK`, ROW EXCLUSIVE). Probe connections are never shared with the workload.
- Probes are scheduled every **10 ms**. Probe *i* has `scheduled_at = t0 + i·10 ms`. Each sample records `scheduled_at`, `started_at`, `finished_at`, outcome.
- **Stall** of a sample = `finished_at − scheduled_at` (measured from the scheduled time so waiting probes cannot hide queued slots).
- Probe `statement_timeout` is **60 s**. A timed-out sample records `value = 60000`, `lower_bound: true`.
- A **gap** is a slot whose start lag (`started_at − max(scheduled_at, previous finished_at)`) exceeds `gap_tolerance_ms` (placeholder 5 ms), or a 10 ms slot inside the migration window with no sample. Gaps are recorded as `probe_gap` observations.
- Stall and start lag are judged on the samples whose `[scheduled_at, finished_at]` intersects the migration window (or the attack window), widened by the coverage tolerance; a late or slow sample wholly in the warm-up or settle window, when the migration holds no lock, is neither a gap nor a stall. A probe error or a timed-out sample anywhere in the series still counts.
- Probing runs from a warm-up window before the migration (placeholder 2 s) to a settle window after it (placeholder 1 s).
- **Sampler** (attribution only, never verdict): `pg_stat_activity` every 10 ms, `pg_blocking_pids()` only for waiting backends. No frequent `pg_locks` queries.
- Invariant `write_stall_budget.<table>` / `read_stall_budget.<table>` (budget per table from `lock_budgets`, default placeholder 200 ms):

| Observations for the table and probe kind | Status |
|---|---|
| any stall `> budget` (including any `lower_bound: true` sample, since 60 s exceeds every budget) | `broken` |
| no stall over budget, but any `probe_error`, `probe_gap`, or missing coverage of the migration window | `unobserved` (incomplete; the proof is `amber`) |
| every slot covered, every sample ok, max stall `≤ budget` | `held` |

### Correctness trial (`pkg/engine/rehearse`)
- Separate fresh clone, fixed fixture (`fixture_seed`), **no workload**.
- For every table touched by the plan, in autocommit, **before** and **after** the migration: `count(*)` and the table checksum.
- **Checksum definition** (the only one; used by the correctness trial and ATK-004):
  - **Column identity**: each compared column has a stable identity = its `attnum` in the *before* snapshot. After the migration, a column maps to an identity by name, or through the plan's rename map (old name → new name, from the AST): a renamed column carries the identity of the original. Columns are ordered by identity on both sides; dropped columns (`attisdropped`) are never included.
  - Each value encoded as `quote_nullable(col::text)`, so NULL (`NULL`) and empty string (`''`) differ; the row is the encoded values joined with `,`.
  - Rows ordered by primary key; a table without a primary key is ordered by the encoded row itself.
  - Checksum = `sha256` over the ordered rows, each terminated by a newline.
  - Consequences: a pure rename gives the same checksum (same identity, same values); a physical column reorder (table rebuilt with a different column order and the same data) gives the same checksum (identities are mapped by name, not by the new `attnum`).
- **Compared columns**: columns present before and after with the same identity (same name, or renamed by the plan), minus columns covered by a declared transformation. A column dropped and re-added under the same name does **not** keep its identity (the drop ends it); it is a recreated column (below).
- **Dropped and recreated columns**: a column the plan drops and that exists again afterwards under the same name (`DROP COLUMN` + `ADD COLUMN`, or a table drop/rename swap) is *recreated*. Unless a declared transformation defines its expected result, it is compared on its own: values differ → `data_preserved` `broken`; values equal → `amber` with observation `unverified_column_change`. A recreated column can never make `data_preserved` `held` without a declaration. A column dropped and not recreated is `broken` unless declared `column_dropped`.
- **Declared expected transformations** (in the change request, part of the manifest): `row_count_delta {table, delta}`, `column_changed {table, column}` (excluded from equality, for example a backfill) and `column_dropped {table, column}`. Nothing else is excused.
- Invariants per touched table: `rows_preserved.<table>` (count equal, or equal to the declared delta) and `data_preserved.<table>` (checksums of compared columns equal, recreated columns as above). A failed checksum query is `amber`, never `held`.

### Migration execution (`pkg/engine/rehearse`)
- The engine runs the migration **exactly as authored**: it does not inject `lock_timeout`, `statement_timeout`, `SET` commands or rewrite statements.
- A transactional file (default) is sent as one simple-protocol batch inside `BEGIN … COMMIT`.
- A file whose first line is `-- pgairlock:no-transaction` is split by the parser into statements, each executed in autocommit, in order (required for `CREATE INDEX CONCURRENTLY`).
- Any statement error records `migration_failed` with SQLSTATE and statement number; the proof verdict is `red`.
- **Migration role (security, normative)**: the migration runs as `pgairlock_rehearse`, which is `NOSUPERUSER NOCREATEDB NOCREATEROLE NOREPLICATION NOBYPASSRLS`, owns the clone database only (and the objects in it), has `CONNECT` on no other database, and is **not** a member (directly or transitively) of `pg_execute_server_program`, `pg_read_server_files`, `pg_write_server_files`, `pg_signal_backend` or any role with those. `lab init` creates the role with these attributes, and before every rehearsal the engine verifies them from `pg_roles` and `pg_auth_members` (recursive `pg_has_role(…, 'MEMBER')`); any deviation fails with `rehearse_role_privileged` (environment error, exit 5) before the migration runs. Consequently a migration with `COPY … TO PROGRAM`, `COPY … FROM PROGRAM`, server-side `COPY … TO/FROM '<file>'`, `pg_read_file` or `lo_import` of a server file fails with `42501` and records `migration_failed`.
- **Engine SQL (security, normative)**: every statement the engine itself generates (probes, counts, checksums, catalog queries, clone DDL, attack helper sessions) uses fixed templates. Identifiers that come from the migration or the catalog (schema, table, column, index, database names) are quoted part by part with `quote_ident` semantics (`pgx.Identifier{schema, name}.Sanitize()`); every value is a bind parameter. Migration-derived text is never concatenated into engine SQL. The migration bytes themselves are sent unchanged (above).

### Operation, lock and required invariants (`pkg/engine/plan`)
| Operation | Lock | Required |
|---|---|---|
| `CREATE INDEX` (plain) | SHARE (blocks writes) | `write_stall_budget`, ATK-005b |
| `CREATE INDEX CONCURRENTLY` | SHARE UPDATE EXCLUSIVE | `write_stall_budget`, ATK-003, non-transactional file |
| `ADD COLUMN` (nullable or constant default) | ACCESS EXCLUSIVE (short) | `read_stall_budget`, `write_stall_budget`, ATK-005a |
| `ADD COLUMN … NOT NULL` without default, `SET NOT NULL` | ACCESS EXCLUSIVE (+ scan) | as above + ATK-001 (old application INSERT) |
| `ADD CONSTRAINT … CHECK` without `NOT VALID` | ACCESS EXCLUSIVE on the table (+ full scan; blocks reads and writes) | `read_stall_budget`, `write_stall_budget`, ATK-005a |
| `ADD CONSTRAINT … CHECK … NOT VALID` | ACCESS EXCLUSIVE on the table (short, no scan) | `read_stall_budget`, `write_stall_budget`, ATK-005a |
| `ADD CONSTRAINT … UNIQUE` / `PRIMARY KEY` without `USING INDEX` | ACCESS EXCLUSIVE on the table (+ index build; blocks reads and writes) | `read_stall_budget`, `write_stall_budget`, ATK-005a |
| `ADD CONSTRAINT … UNIQUE` / `PRIMARY KEY` `USING INDEX` | ACCESS EXCLUSIVE on the table (short, attaches an existing index) | `read_stall_budget`, `write_stall_budget`, ATK-005a |
| `ADD CONSTRAINT … FOREIGN KEY` without `NOT VALID` | SHARE ROW EXCLUSIVE on both tables (+ scan; blocks writes, not reads) | `write_stall_budget` of both tables |
| `ADD CONSTRAINT … FOREIGN KEY … NOT VALID` | SHARE ROW EXCLUSIVE on both tables (short, no scan) | `write_stall_budget` of both tables |
| `VALIDATE CONSTRAINT` (CHECK or FK) | SHARE UPDATE EXCLUSIVE on the table; FK also ROW SHARE on the referenced table | `read_stall_budget`, `write_stall_budget` of the table (both tables for FK) |
| `RENAME`, `DROP COLUMN/TABLE`, type change | ACCESS EXCLUSIVE (type change may rewrite) | `read_stall_budget`, `write_stall_budget`, ATK-005a; plus one-way: ATK-001, ATK-004 (or a DBA exception) |
| `DROP INDEX` (plain) | ACCESS EXCLUSIVE on the index's table | `read_stall_budget`, `write_stall_budget`, ATK-005a |
| `DROP INDEX CONCURRENTLY` | SHARE UPDATE EXCLUSIVE on the index's table | `write_stall_budget`, non-transactional file |
| `ALTER TABLE … DROP CONSTRAINT` | ACCESS EXCLUSIVE on the table; a foreign key also ACCESS EXCLUSIVE on the referenced table (checked on PG 17) | `read_stall_budget`, `write_stall_budget`, ATK-005a (of both tables for a foreign key) |
| unknown to the parser, or not resolved by the plan | — | operation `unknown`, requires `statement_understood`: proof is `amber` |
| `DELETE`, `UPDATE` of an existing table | not modeled (cascades and triggers may reach other tables) | the table is a subject: `rows_preserved`, `data_preserved` (lost or changed data is `red` unless declared); operation `unknown`, requires `statement_understood`: never `green` |

Every statement of every touched table also requires `rows_preserved` and `data_preserved`. A statement the plan does not understand (unknown to the parser, an unsupported form such as a `TEMPORARY` table, or a name it cannot resolve: a dotted or catalog-qualified identifier, an unqualified name unless rehearsal confirmed that `current_schemas(false)` of the rehearsal role is exactly `{public}` (`plan.Options.PublicSearchPath`), an unqualified name after a `search_path` change or after a temporary table of that name, `VALIDATE` of a constraint not added earlier in the file; `DROP INDEX` of an index and `DROP CONSTRAINT` of a constraint that were neither created earlier in the file nor given in `plan.Options` (`pgairlock diff` gives the old dump's indexes and constraints), or either with `CASCADE`; or any statement after transaction control other than a leading `BEGIN` (only `SET`/`RESET` before it, whose session settings stay in force, so `SET lock_timeout …; BEGIN; …; COMMIT;` stays modeled) and a trailing `COMMIT`, such as a `COMMIT` or `ROLLBACK` in the middle, `AND CHAIN`, `SAVEPOINT`, `ROLLBACK TO` or `RELEASE`, after which PGA006 also counts no `lock_timeout`) keeps that in the proof: `operation: unknown` and the requirement `statement_understood`, an additive contract value no evidence can satisfy (undeclared it is unchecked; a declared `statement_understood.<subject>` has a kind code cannot verify), so the proof is `amber`, never `green`. Only a `CREATE TABLE` the plan understands exempts its table from probes: never a temporary table or an unresolved name. ATK-003 is P1: until it ships, its absence makes a CIC change `amber`, never `green`.

A table the file created earlier is not a subject: nothing of it is required or measured. For an unqualified name this also holds without a confirmed search path, while nothing in between can change what the name resolves to (`pkg/engine/plan/newtable.go`, #321); the statement then stays unknown, so the proof is at best `amber`.

### Informational change classification (#16 / #20)
- Every proof statement carries `one_way`: true for RENAME (including unsupported rename targets), DROP COLUMN/TABLE and type changes. Any such subcommand marks the whole statement. A down migration does not erase the marker; false does not guarantee rollback.
- `change.class` is computed from the entire forward plan, including statements without existing-table subjects. `expand` means only modeled additive, reversible operations (indexes, nullable columns, tables), ignoring SET and transaction wrappers. Restrictive constraints and NOT NULL additions conservatively remain `one_way`.
- `contract` means modeled index/constraint removals whose names and owning tables are recreated by an understood down plan. This records structural intent, not definition or data equality: ATK-004 still verifies restoration. Missing down, unknown operations, empty plans and all one-way operations yield `one_way`.
- Mixed plans use `one_way` before `contract` before `expand`. Classification and markers never affect verdict computation or required attacks.

## Contracts (schemas, API, CLI, MCP)
- `schema/proof.json`: `trials[]` (`kind: performance|correctness`, `clone`, `workload_sha`, `offered_qps`, `completed_qps`, `fixture_seed`, `observation_ids`), `observations[]` (`id`, `type`, `probe`, `subject`, `value`, `lower_bound`, `scheduled_at`, `started_at`, `sha`), `invariants[]` (`id`, `required`, `budget_ms`, `status: held|broken|unobserved`, `evidence`). Terminology: where this spec and the attacks spec say an invariant is "`amber`", the proof records `status: unobserved` and `proof.ComputeVerdict` makes the proof `amber`; the verdict is always recomputed by code from the observations (`schema/proof.v1.json`, `schema/README.md`).
- Observation types introduced: `clone_created_ms`, `probe_stall_ms`, `probe_error`, `probe_gap`, `workload_stats`, `row_count`, `table_checksum`, `migration_statement`, `migration_failed`, `unverified_column_change`, `sampler_wait` (attribution).
- CLI: `pgairlock lab init`, `pgairlock rehearse <cr> [--json]`; exit 0 green, 1 red, 3 amber, 5 environment error.
- Error codes: `source_not_lab_template`, `lease_timeout`, `lease_lost`, `migration_failed`, `rehearse_role_privileged`.
- Manifest adds: workload sha, QPS, concurrency, fixture seed, budgets, `gap_tolerance_ms`, `server_version_num`, engine version.

## Data model
- `clone_leases(server primary key, fencing_token bigint, holder_run, clone_name, pending_drop, acquired_at, heartbeat_at, expires_at)`; `fencing_token` from sequence `lease_fence`, never reused.
- `observations(proof_id, obs_id, json)`: one row per observation of a recorded proof; the JSON is the `observation.v1.json` document.
- `lock_budgets(project, invariant, budget_ms)`: one row per budget invariant id (for example `write_stall_budget.public.orders`); a missing row uses the default placeholder. Changing a row is a manifest-input mutation (approval spec).

## Invariants and acceptance criteria
Clone
- **R-AC1** Given `golden` prepared by `lab init`, When a rehearsal starts, Then a clone `pgairlock_clone_<cr>_<n>` is created via `TEMPLATE golden` from database `postgres`, and `clone_created_ms` is an observation.
- **R-AC2** (invariant) Given a rehearsal that ends with success, an error, or SIGINT, When the server is inspected, Then the clone no longer exists.
- **R-AC3** Given two rehearsals started at the same time, When the second requests a clone, Then it waits for the lease and starts only after the first released it; at no moment do two clones exist.
- **R-AC3b** (negative, invariant) Given worker W1 holding the lease with token 7 and paused until the lease expires, When W2 takes over, Then W2 wins token 8 in one conditional update, drops W1's recorded clone and confirms it is gone before creating its own; When W1 resumes and attempts any clone operation, Then it is refused with `lease_lost`, W2's clone is untouched, and W1 drops nothing.
- **R-AC3c** (negative, invariant) Given an expired lease and two workers racing to take it over, When both run the conditional update, Then exactly one wins; the loser gets `lease_lost`, drops nothing and creates nothing; exactly one clone exists afterwards.
- **R-AC3d** (negative) Given W1 paused after validating its token but before executing `CREATE DATABASE` (or `DROP DATABASE`), When its lease expires and W2 attempts takeover, Then W2 waits until W1's operation finishes or is cancelled, and W1's next operation is refused with `lease_lost`; W1 never acts on W2's clone.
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
- **R-AC16b** (negative, invariant) Given a populated column that the migration drops and re-adds under the same name, without a declared transformation, When data is compared, Then `data_preserved.<table>` is `broken` (values lost) or `amber` (`unverified_column_change`, values restored), never `held`.
- **R-AC16c** Given two tables with the same rows and columns in a different physical order, When their checksums are computed, Then they are equal; given NULL in one and `''` in the other, Then they differ; a dropped column never contributes.

Execution and plan
- **R-AC17** (invariant) Given any migration, When it is executed, Then the statements sent to the server are byte-identical to the file (plus `BEGIN`/`COMMIT` for transactional files); no `SET` is injected.
- **R-AC18** Given a `-- pgairlock:no-transaction` file with `CREATE INDEX CONCURRENTLY`, When it is executed, Then each statement runs in autocommit and succeeds; the same statement in a transactional file records `migration_failed` (SQLSTATE 25001) and the verdict is `red`.
- **R-AC19** Given each row of the operation table, When the plan is generated, Then the operation, lock and required invariants match the table; a statement unknown to the parser makes the proof `amber`.
- **R-AC20** (security, negative) Given a migration that creates a table and columns whose names contain `"`, `;` and `--` (for example `"a""b; DROP TABLE x --"`), When the rehearsal runs probes, counts and checksums on them, Then every engine statement quotes them correctly, the clone's statement log contains only the migration bytes and the fixed templates (no injected statement), and table `x` still exists.
- **R-AC16d** Given a pure `RENAME COLUMN` on a populated table, When data is compared, Then before and after checksums are equal and `data_preserved` is `held`.
- **R-AC3e** (invariant) Given any lab operation and a concurrent takeover, When both run, Then both take the advisory lock before the lease row (no deadlock), validation and heartbeat are short committed transactions, and the lab statement runs on an autocommit connection.
- **R-AC3f** (negative, invariant) Given a winner that crashes after the takeover update but before dropping `pending_drop`, When pgairlock restarts, Then the startup sweep drops the recorded clone and clears `pending_drop`.
- **R-AC3g** (negative, invariant) Given W1 holding the lease and running a lab step that lasts longer than `takeover_wait` (for example 90 s against `takeover_wait` 60 s and `lease_ttl` 30 s), while heartbeating every `lease_ttl/3`, When W2 waits for the lease, Then `expires_at` stays in the future throughout, W2 cancels and terminates nothing, W1's step completes and its result is kept with W1's token unchanged, and W2 obtains the lease only after W1 releases the advisory lock.
- **R-AC3h** (negative, invariant) Given W1 holding the advisory lock whose heartbeats have stopped (heartbeat goroutine blocked) until `expires_at <= now()`, When W2 has waited `takeover_wait`, Then W2 cancels W1's lab backends and terminates W1's lock backend from its admin connection (not its lock connection), runs the takeover update only after none of W1's lab backends is present in `pg_stat_activity`, and W1's next validation or heartbeat fails with `lease_lost`.
- **R-AC3i** (invariant) Given any lab operation that ends with success, `lease_lost`, an error, a panic or SIGINT, When it returns, Then the advisory lock is no longer held by its session (`pg_locks` shows no lock for the key from that backend).
- **R-AC21** (security, negative, invariant) Given a migration containing `COPY (SELECT 1) TO PROGRAM 'touch <canary path>'` (canary path unique per run, on the lab server host), When the rehearsal runs, Then the statement fails with SQLSTATE `42501`, the canary file does not exist afterwards, the proof records `migration_failed` with that SQLSTATE and statement number, and the verdict is `red`. Given `pgairlock_rehearse` granted `pg_execute_server_program` (or `SUPERUSER` or `CREATEDB`), When a rehearsal starts, Then it fails with `rehearse_role_privileged` before any migration statement is sent.

## Risks and impact
- Measurement noise on a laptop or CI runner: mitigated by serialization, dedicated probe connections, pass^3 and spike-calibrated budgets. False `held` is the critical failure; false `amber` is acceptable.
- Clone leaks fill the disk: cleanup on every exit path plus startup sweep.
- Checksums on large tables are slow: correctness uses the small fixed fixture only.

## Test plan
RED first for every row. Unit tests run without a database; integration tests use `-tags integration` and fresh clones.

| Criterion | Test | Layer |
|---|---|---|
| R-AC1, R-AC2, R-AC4 | `TestClone_CreateAndCleanup`, `TestClone_CleanupOnSignal`, `TestClone_StartupSweep` (`pkg/engine/clone`) | integration |
| R-AC3, R-AC3g | `TestClone_LeaseSerializes` (also: W1 runs a lab step longer than `takeover_wait` while heartbeating; asserts W1 is not fenced out, no backend of W1 is cancelled, W1's token is unchanged, W2 starts after W1 releases) | integration |
| R-AC3b | `TestClone_LeaseExpiryOldWorkerRefused` (pause W1 past expiry, W2 takes over, resume W1) | integration |
| R-AC3c | `TestClone_TakeoverTwoRacers` (barrier before the conditional update) | integration |
| R-AC3d | `TestClone_PauseBetweenValidationAndExecution` (hook pauses W1 after validation, before CREATE/DROP) | integration |
| R-AC5 | `TestClone_RefusesNonTemplateSource` (a session held open on the source is still alive afterwards; no new database exists) | integration |
| R-AC6, R-AC7 | `TestRehearse_PlainIndexBreaksWriteStall`, `TestRehearse_ConcurrentIndexHolds` (pass^3 in CI) (`pkg/engine/rehearse`) | integration |
| R-AC8–R-AC10 | `TestStallVerdict_*` table test: timeout, error, gap, uncovered slot, all-ok (`pkg/engine/probe`) | unit |
| R-AC11, R-AC11b | `TestRehearse_ForeignKeyProbesBothTables`, `TestRehearse_CheckConstraintBlocksReadsAndWrites` | integration |
| R-AC12 | `TestProof_WorkloadRecordedAndNotChecked` | unit |
| R-AC13–R-AC16 | `TestCorrectness_ChecksumStableAndNullSafe`, `TestCorrectness_DeclaredBackfill`, `TestCorrectness_LostRowsBreaks`, `TestCorrectness_UndeclaredChangeBreaks` | integration |
| R-AC16b | `TestCorrectness_DropRecreateColumnNeverHeld` (populated column, both lost and restored values) | integration |
| R-AC16c | `TestChecksum_PhysicalReorderEqual`, `TestChecksum_NullVsEmptyDiffer`, `TestChecksum_DroppedColumnExcluded` | integration |
| R-AC17, R-AC18 | `TestExecute_NoInjection` (statement log on clone), `TestExecute_NoTransactionHeader` | integration |
| R-AC19 | `TestPlan_OperationTable` (one case per row, plus unknown), `TestPlan_DropIndexAndConstraint`, `TestPlan_DropResolvedFromEarlierStatements` (`pkg/engine/plan`) | unit |
| R-AC20 | `TestEngineSQL_IdentifierInjection` (statement log on the clone) | integration |
| R-AC16d | `TestChecksum_RenameEqual` | integration |
| R-AC3e, R-AC3f, R-AC3g, R-AC3h | `TestLease_LockOrderNoDeadlock` (also: a lab step longer than `takeover_wait` with a concurrent takeover attempt; asserts no deadlock and the live holder is not fenced out; and the stale-holder case: heartbeats stopped, cancel from the admin connection, takeover only after the old backends are absent from `pg_stat_activity`), `TestLease_PendingDropSweep` | integration |
| R-AC3i | `TestLease_UnlockOnEveryExitPath` (success, `lease_lost`, error, panic, SIGINT) | integration |
| R-AC21 | `TestRehearse_CopyToProgramRefused` (canary file absent; proof `migration_failed` `42501`, `red`), `TestRehearse_RoleVerifiedBeforeRun` | integration |

## What this does not prove
Evidence from this workload on this clone: not production traffic, data volume, vacuum state, replication lag or timing. Objects outside the comparison model are listed in `not_checked`.

## Changelog
- 2026-11-28: first draft.
- 2026-11-28: review round 6 (#54): heartbeat every `lease_ttl/3` on the lock connection during the lab step; takeover only after `expires_at <= now()`, cancel/terminate from a second (admin) connection, proceed only once the old backends are gone; advisory lock released on every exit path (R-AC3g–R-AC3i). `pgairlock_rehearse` pinned as non-superuser, no `CREATEDB`, clone owner only, outside the server-file/program roles; `COPY … TO PROGRAM` canary test (R-AC21).
- 2026-11-28: review rounds 3–5 (#57): lease protocol with a session-level advisory lock for the whole lab operation, short committed validate/heartbeat transactions, advisory lock before the row lock on both paths, `pending_drop`, autocommit lab connection; checksum column identity carried through renames; RENAME/DROP/type change require read and write stall invariants and ATK-005a; engine SQL identifier quoting and injection regression; data model aligned with the store (`lock_budgets` per invariant, `observations` per proof); invariant `unobserved` terminology.
- 2026-11-28: review round 2: single conditional-update takeover, check-and-use under one advisory lock, one checksum definition, dropped/recreated columns unverified unless declared.
- 2026-11-28: review round 1: lease fencing token and takeover reconciliation; CHECK, FK, NOT VALID and VALIDATE rows split with their locks.
