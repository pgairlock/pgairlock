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
- spike run at 2M and 5M rows, 3 runs each; REPORT.md

## Decisions / open questions
- The lab Postgres for this spike is the Docker container on 127.0.0.1:55432 (as instructed for this task), not native Homebrew PG as the contract prefers. Docker VM noise is recorded in the report.
- Lease: `pg_try_advisory_lock` on the admin connection (the contract says "lease in the state DB"; the state DB does not exist yet).

## Friction log
- The pre-commit gitleaks Docker fallback scans 0 commits in a worktree (the container cannot resolve the worktree's .git file) and does not fail. Local secret scanning is silently skipped in worktrees.
- `go mod tidy` resolved pgx v5.13.0; the contract lists v5.11.
- Integration tests share the cluster-wide clone lease and the `pgairlock_golden_it` template, so they need `-p 1`.
