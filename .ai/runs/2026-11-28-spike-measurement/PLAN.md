# spike-measurement: plan
Issue: n.a. (spike)   Spec: technical contract sections 3, 4.3, 4.5, 4.6   Branch: feat/spike-measurement

## Agreement (before any code)
- Goal / who benefits: prove that per-table read and write probes on a fresh template clone can tell a dangerous migration from a safe one with numbers. Every later verdict (`read_stall_budget`, `write_stall_budget`, ATK-005a/b) builds on this. Benefits the engine track and the DBA who reads the Proof.
- Scope:
  - `lab/cmd/labgen`: deterministic generator for `pgairlock_golden` (`customers`, `customer_interactions`, sentinel rows, ANALYZE, IS_TEMPLATE + ALLOW_CONNECTIONS false), COPY, `-rows`, `-seed`, `-force`.
  - `pkg/engine/clone`: `CreateFromTemplate`, `Drop`, `CleanupStale`, advisory-lock lease, creation duration, `source_not_lab_template`.
  - `pkg/engine/probe`: READ and WRITE probes on dedicated connections every 10 ms; samples with scheduled/started/duration/error/lower_bound; max stall, p95, sampling gaps.
  - `lab/cmd/spike`: scenarios S1-S5 on fresh clones, 3 runs each, Markdown table + JSON.
  - Integration tests (`//go:build integration`) for clone and probe with a small fixture; unit tests for statistics.
  - `REPORT.md` with real numbers.
- Out of scope: workload generator, sampler (`pg_stat_activity` attribution), Proof/observation mapping, CLI `lab init`, PG roles, correctness rehearsal, attack registry packages.
- Success criteria (checkable):
  - `go build ./... && go vet ./... && go test ./...` pass.
  - `go test -tags integration ./pkg/engine/... ./lab/...` pass against the lab DB.
  - The spike produces a table with 3 runs per scenario; REPORT states whether S1 vs S2 and S3 vs S4 separate.
- Sources of truth: technical contract 4.3 (clone), 4.5 (probes), 4.6 (ATK-005a/b), 3.3 (locks per operation); PostgreSQL 17 docs on lock modes.
- Proof that will be captured: `results.json` + Markdown table from `lab/cmd/spike`, test output.

## Phases
- [x] 1. failing tests (RED): stats unit tests, clone + probe integration tests
- [x] 2. implementation (GREEN): labgen, clone, probe, spike
- [x] 3. run the spike (2M, then 5M if time allows), REPORT.md

## Progress
<!-- one line per step: time, what, commit sha -->
- plan committed (1d44c1d)
- labgen + golden package, determinism integration test (b90c836)
- clone package: FILE_COPY clone, advisory-lock lease, stale cleanup, refusal of non-templates (4919f3c)
- probe package: stats unit tests first (RED: build failed), then runner + integration tests (5d7105b)
- spike command S1-S5 (0c10fa3)
- spike run at 2M and 5M rows, 3 runs each; REPORT.md (4ca9071)

### Review fixes (independent review of PR #55, six findings accepted)
- F5 probe rollback/reconnect (dfe1804). RED: `TestBrokenConnectionIsReplacedBeforeNextSample` did not build (`undefined: newRunning`); `TestStatementTimeoutIsLowerBoundAndError` extended to require a successful sample after the lock is released.
- F1+F2 clone lease (debb0ea). RED on the old lease code (with only `ErrNotLeaseHolder` declared):
  ```
  clone_integration_test.go:163: cleanup from a second session while the lease is held: err = <nil>, want clone_lease_busy
  --- FAIL: TestCleanupStaleDoesNotDropActiveClone
  clone_integration_test.go:189: drop of a name this session did not create: err = <nil>, want clone_not_lease_holder
  --- FAIL: TestDropOfOtherNameCannotReleaseLease
  ```
- F3 connection guard (01e3325). RED: `TestCheckLabConfigAccepts/Rejects`, `TestLabPort` did not build (`undefined: LabPort`, `CheckLabConfig`).
- F4 missing measurements (a8dea72). RED on the old table code:
  ```
  table_test.go:67: missing probe column 7 = "0 / 0", want n/a
  table_test.go:79: empty series rendered as "3 / 3", want n/a (never as a 0 ms stall)
  table_test.go:94: timed-out read CI = "4000 / 4000", want lower bounds
  table_test.go:108: partial = "100 / 100"
  ```
- F6 scenario integration tests (9c3a991). The first run of the new tests found a real bug: the deferred run validation in `runOne` changed a copy of the returned result, so every run was reported `INCOMPLETE []`. Fixed with named results. RED by breaking the scenarios on purpose (reverted afterwards):
  - S2 wrapped as `BEGIN; CREATE INDEX CONCURRENTLY …; COMMIT`:
    ```
    S2: ERROR CONCURRENTLY must be a single statement outside any transaction: "BEGIN; CREATE INDEX CONCURRENTLY ON customer_interactions(kind); COMMIT"
    --- FAIL: TestScenarioS1VsS2WriteStall
    scenarios_test.go:38: CONCURRENTLY must be a single statement outside any transaction: …
    --- FAIL: TestScenarioCatalogRunsConcurrentlyOutsideTransactions
    ```
  - The same with the guard disabled as well, so Postgres itself rejects it:
    ```
    S2: clone 36ms; step 1ms 25001; …
    scenarios_integration_test.go:96: S2 must run CREATE INDEX CONCURRENTLY outside a transaction, got 25001 ERROR: CREATE INDEX CONCURRENTLY cannot run inside a transaction block (SQLSTATE 25001)
    --- FAIL: TestScenarioS1VsS2WriteStall
    ```
  - S4 without `lock_timeout`:
    ```
    S4: clone 37ms; step 1004ms ok; read:customer_interactions max 1000.0; write:customer_interactions max 1000.1; …
    scenarios_integration_test.go:139: S4 DDL: sqlstate "" (), want 55P03 lock_not_available
    --- FAIL: TestScenarioS3VsS4Convoy
    ```
  GREEN (100k-row fixture): S1 write stall 48.6 ms vs S2 1.6 ms; S3 read/write 1001.7 ms for a 1 s hold; S4 55P03 after 105 ms, stalls 102.7 ms.

### Review fixes, round 2 (four findings accepted)
- R2-2 censoring (a53ae6f). RED:
  ```
  censor_test.go:21: censored below median and max: got 50 / 60, want ≥ 50 / ≥ 60
  censor_test.go:21: censored below, even count: got 45 / 70, want ≥ 45 / ≥ 70
  censor_test.go:29: cell = "50 / 60", want "≥ 50 / ≥ 60"
  ```
- R2-1 scenario expectations (2656a7a). RED with the expectation check disabled:
  ```
  validate_test.go:35: S1: an unexpected DDL error must make the run incomplete, issues=[]
  validate_test.go:44: missing VALIDATE step not flagged: []
  validate_test.go:61: absent lock wait not flagged (sync=<nil>): []
  validate_test.go:77: S4 ending in "" must be incomplete (want 55P03): []
  validate_test.go:93: a failed intermediate step must make the run incomplete
  ```
- R2-4 clone drop failure (2656a7a). RED with the old drop handling (stderr only):
  ```
  scenarios_integration_test.go:163: run() = <nil>, want an error so the command exits non-zero
  --- FAIL: TestDropFailurePropagatesToRunErrorAndExitCode
  ```
- R2-3 client-side deadlines (54757e4). (see below for round 3)

### Review fixes, round 3 (five findings accepted)
- R3-1 ownership by exact name + OID (65784b3). A real `hashtext()` collision exists among clone names (`pgairlock_clone_it_h26580` / `pgairlock_clone_it_h315576`). RED on the hash-based lease:
  ```
  drop of colliding name pgairlock_clone_it_h315576 (clone is pgairlock_clone_it_h26580): err = <nil>, want clone_not_lease_holder
  drop of a same-name database with a different OID: err = <nil>, want clone_not_lease_holder
  ```
- R3-2 convoy goroutine (073ade4). RED: `TestConvoyEarlyReturnWaitsForDDL` under `-race`: `WARNING: DATA RACE` (m closed while the DDL goroutine used it).
- R3-3 cross-process lab lock (7d4064a): `labtest.Main` in every integration package; `go test -tags integration ./...` passes without `-p 1`. Incomplete templates are rebuilt (`TestEnsureTemplateRebuildsIncompleteAndReusesComplete`).
- R3-4 S1/S2 on a 1M-row template (eb11dfd): S1 write stall 393–494 ms (tracks the build), same-run noise floor 2.0–2.3 ms, CONCURRENTLY 1.7–2.7 ms (3 runs).
- R3-5 options/aggregation/hang waits (291c47d, 8b5bd02). RED: `options{…}.selected undefined`; `column 4 = "4700 / 9000" includes the incomplete run`, `no complete run: column 5 = "9000 / 9000", want n/a`.
- R2-3 note continued: RED with `StartWith` as a wrapper without deadlines: the test hung in `Runner.Stop` until `panic: test timed out after 20s`. GREEN: `Stop()` with an unresponsive server returned in 253–257 ms (3 runs, bound 1.5 s).

## Decisions / open questions
- The lab Postgres for this spike is the Docker container on 127.0.0.1:55432 (as instructed for this task), not native Homebrew PG as the contract prefers. Docker VM noise is recorded in the report.
- Lease: `pg_try_advisory_lock` on the admin connection (the contract says "lease in the state DB"; the state DB does not exist yet).

## Friction log
- The pre-commit gitleaks Docker fallback scans 0 commits in a worktree (the container cannot resolve the worktree's .git file) and does not fail. Local secret scanning is silently skipped in worktrees.
- `go mod tidy` resolved pgx v5.13.0; the contract lists v5.11.
- The scenario integration tests run on a 100k-row fixture, where the S1 stall is only about 50 ms; a server pause like the one in REPORT.md (about 100 ms) could make the S1/S2 ratio assertion flaky. Watch CI and raise the fixture size if it flakes.
- Integration tests share the cluster-wide clone lease and the `pgairlock_golden_it` template, so they need `-p 1`.
