# ATK-006: autovacuum-style blocker (SHARE UPDATE EXCLUSIVE holder)
Status: draft
Date: 2026-12-02   Issue: #249   Related: `2026-12-01-failure-gallery.md`, `2026-12-01-lock-attributed-stalls.md`   Extends: `2026-11-28-attacks-core.md`   Supersedes: —

## TLDR
A new catalog attack, ATK-006, holds `SHARE UPDATE EXCLUSIVE` on a touched table for `hold_ms`, the lock an autovacuum holds, and checks that the migration's DDL does not queue writes on that table behind it beyond the write budget. It is required for every statement whose lock conflicts with both `SHARE UPDATE EXCLUSIVE` and `ROW EXCLUSIVE` (writes): `SHARE`, `SHARE ROW EXCLUSIVE` and `ACCESS EXCLUSIVE`. It is the blocker mode the failure gallery needs for the GitLab case (#249).

## Problem
ATK-005a stages a long reader (`ACCESS SHARE`). That reader does not conflict with `SHARE` (plain `CREATE INDEX`) or `SHARE ROW EXCLUSIVE` (`ADD FOREIGN KEY`), so a migration with those statements and no `lock_timeout` is never tested against the blocker that production meets on large tables: a vacuum. A regular autovacuum cancels itself when it blocks a conflicting lock request; one run to prevent transaction ID wraparound does not, and it can run for hours. A DDL queued behind it queues every write (and, for `ACCESS EXCLUSIVE`, every read) on the table behind itself until it gets the lock or its `lock_timeout` fires.

## Scope / Out of scope
In scope: the attack package `pkg/engine/attack/atk006` (doc, bad and good fixtures, invariant id, `decide.go`, implementation), its registration, the plan-table wiring, the adversary parameter schema (`hold_ms`, as ATK-005a).

Out of scope:
- A real (auto)vacuum as the blocker. `VACUUM` cannot be held open on demand and its duration depends on table size; `LOCK TABLE <t> IN SHARE UPDATE EXCLUSIVE MODE` in an open transaction holds the same lock mode and, like an anti-wraparound autovacuum, does not give it up to a waiting DDL. Pages and reports say "an autovacuum-style blocker", never "autovacuum".
- Statements that take only `SHARE UPDATE EXCLUSIVE` (`CREATE INDEX CONCURRENTLY`, `VALIDATE CONSTRAINT`, `DROP INDEX CONCURRENTLY`). They wait behind a vacuum but block neither reads nor writes while waiting; that is a migration-duration problem (a blocked deploy), not a stall budget, and is not judged here.
- Read stalls behind `ACCESS EXCLUSIVE`: ATK-005a judges reads; ATK-006 judges writes (every lock it is required for blocks writes, not every one blocks reads).

## Proposed solution

### ATK-006 autovacuum-style blocker
- Params: `table` (from the plan subjects of a statement that requires ATK-006), `hold_ms` (1000–30000, default 5000, the ATK-005a placeholder).
- Invariant: `write_stall_budget.<table>`.
- Do: on a fresh clone, session B runs `BEGIN; LOCK TABLE <table> IN SHARE UPDATE EXCLUSIVE MODE` and keeps the transaction open for `hold_ms`. Write probes run on `<table>` throughout (same series, lock sampler and lock_wait/v1 judgement as ATK-005a's read series). Then the migration starts, exactly as authored.
- Materialized when: the migration backend is observed waiting on a lock with B in its `pg_blocking_pids()`, **and** at least one write probe is observed waiting with the migration backend among its blockers.
- Broke when: a write stall (the proven lock wait of the write series) exceeds the budget, a timed-out probe included; **or**, after materialization, the DDL failed with any SQLSTATE other than `55P03`.
- Held when (all of): materialized; write-probe coverage of the attack window (B's lock until the DDL returned and B released) is complete; max write stall ≤ budget; the DDL committed or failed with `55P03` within the budget.
- Inconclusive when: not materialized, or coverage is incomplete and no stall exceeded the budget (`incomplete_probe_coverage`), or the run stopped before measuring.
- Every exit path assigns a status explicitly. B is held for its full `hold_ms` even after the DDL gave up, as in ATK-005a.

### Plan wiring
The operation table adds ATK-006 to every operation whose lock is `SHARE` (`create_index`), `SHARE ROW EXCLUSIVE` (`add_fk`, `add_fk_not_valid`) or `ACCESS EXCLUSIVE`. These locks conflict with `SHARE UPDATE EXCLUSIVE` and with writers' `ROW EXCLUSIVE`. Subjects are the statement's subjects, as for ATK-005a.

## Contracts (schemas, API, CLI, MCP)
No schema change: `ATK-006` matches the attack id pattern of `proof.v1.json` and `gallery-case.v1.json`. The manifest's `attack_registry` gains `ATK-006` v1 (the registry's convention for a new template; the engine version is unchanged, since the registry entry already changes every manifest sha) and plans gain the requirement. The frozen v1 plan and manifest fixtures (`pkg/engine/plan/testdata/v1compat`, `pkg/engine/rehearse/testdata/v1compat`) and the CLI plan/diff goldens change only by that addition; the maintainer delegated their regeneration to this change. The adversary prompt (`pkg/llm/prompts/adversary.md`) names ATK-006 and its `hold_ms`, pinned by `TestAdversaryPrompt_NamesEveryAttackWithHoldMS`; the attack reference page is generated by `cmd/docsgen`.

## Invariants and acceptance criteria
- **V-AC1** Given the ATK-006 `bad` fixture (`CREATE INDEX` without `lock_timeout` on the populated table) and a held `SHARE UPDATE EXCLUSIVE` blocker, When the attack runs, Then the migration is observed waiting on the blocker, a write probe waiting on the migration, the write stall exceeds the budget, and status is `broke` citing a `probe_lock_wait_ms`.
- **V-AC2** Given the `good` fixture (`SET lock_timeout = '50ms'`, same DDL), When the attack runs, Then the DDL fails with `55P03` within the budget, coverage is complete, and status is `held`.
- **V-AC3** (negative) Given a run whose convoy did not materialize, or a materialized run with a probe gap and no stall over the budget, Then status is `inconclusive`, never `held`; given a materialized run whose DDL failed with a SQLSTATE other than `55P03`, Then status is `broke`.
- **V-AC4** Given a statement taking only `SHARE UPDATE EXCLUSIVE` (`CREATE INDEX CONCURRENTLY`), Then the plan does not require ATK-006; given `create_index`, `add_fk` or an `ACCESS EXCLUSIVE` operation, Then it does.

## Risks and impact
- Rehearsal time: one more clone and a `hold_ms` hold per subject of every statement that requires ATK-006 (5 s by default; most `ACCESS EXCLUSIVE` statements already pay it for ATK-005a).
- Overlap with ATK-005a for `ACCESS EXCLUSIVE`: both break on the same DDL without `lock_timeout`, one on reads and one on writes. That is intended: the reports name different blockers.

## Test plan
| Criterion | Test | Layer |
|---|---|---|
| V-AC1–V-AC3 (status table) | `atk006.TestDecide`, `atk006.TestDecideStopped` | unit (RED first: written before `decide.go`) |
| V-AC1, V-AC2 | `TestATK006_Bad`, `TestATK006_Good` in `pkg/engine/rehearse` | integration (RED first: fail while ATK-006 is not registered) |
| V-AC4 | `TestPlan_ATK006Wiring` | unit |
| registry | `TestRegistry_EveryAttackHasBadAndGood` | unit |
| prompt | `TestAdversaryPrompt_NamesEveryAttackWithHoldMS` (RED against the old prompt) | unit |

## What this does not prove
How long a real vacuum would hold the lock, or that autovacuum would start on the table at the time of the migration. ATK-006 shows only what the migration does to writes while some session holds `SHARE UPDATE EXCLUSIVE` for `hold_ms`.

## Changelog
- 2026-12-02: draft (#249).
- 2026-12-02: maintainer decisions via the orchestrator: goldens regenerated in this change, adversary prompt names ATK-006, no engine version bump.
