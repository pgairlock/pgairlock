---
title: How it works
description: Rehearse, attack, prove, approve.
sidebar:
  order: 2
---

## Rehearse

A rehearsal clones the lab template (one clone at a time) and runs two trials, each on its own fresh clone:

- **Performance trial.** A declared synthetic workload runs while dedicated read and write probes hit every table the migration touches every 10 ms. A probe's stall is measured from its scheduled time, so waiting probes cannot hide queued slots. A probe that times out records a lower bound ("≥"); an error is recorded as an error, never as a short stall.
- **Correctness trial.** On a fixed fixture without load, row counts and checksums of every touched table are taken before and after, so lost or changed rows show up.

The migration runs exactly as written: pgairlock never injects `lock_timeout` or rewrites statements. Files whose first line is `-- pgairlock:no-transaction` run statement by statement in autocommit.

## Plan

Each statement is classified by operation and lock, and the plan lists what must be proven for it: for example a plain `CREATE INDEX` takes SHARE (writers wait) and requires the write stall budget and the blocked-writes attack. Statements the planner does not understand can never produce a green proof.

## Attack

Attacks are templates from a registry, each with a bad and a good example. Every attack runs on its own fresh clone and synchronizes on observed backend state. If the conflict it needs did not happen, the attack is **inconclusive**, which makes the proof amber, never green. See the [attack reference](/pgairlock/reference/attacks/atk-001/).

## Prove

The Change Proof records:

- numbered observations (`O-1`, `O-2`, …) with values, timestamps and hashes;
- invariants (`held`, `broken`, `unobserved`) with the observations they rest on;
- attacks with "tried, expected, got" reports;
- warnings and what was **not checked** (neither changes the verdict);
- model notes, which may only cite observations and never decide anything.

The verdict is computed by code: **red** when a required invariant is broken or the migration failed, **amber** when evidence is incomplete, **green** otherwise. The proof has a digest; the manifest hash covers the migration bytes, the template, the workload, budgets and engine version.

## Approve

A DBA approves in the console. Approval is bound to the proof digest, the manifest, the target environment and the expected schema. The author of a change, or the owner of the agent token that proposed it, cannot approve it. Any edit makes the proof and the approval stale. An amber proof can be approved only as an audited exception with a reason, and it stays amber.

## What it catches

| Risk | Example | How pgairlock detects it | Verdict |
|---|---|---|---|
| Write stall during an index build | plain `CREATE INDEX` on a busy table | measured write lock wait over budget; [ATK-005b](/pgairlock/reference/attacks/atk-005b/); lint [PGA001](/pgairlock/reference/rules/pga001/) | red |
| Lock convoy behind a long reader | `ALTER TABLE` without a short `lock_timeout` | [ATK-005a](/pgairlock/reference/attacks/atk-005a/) holds a reader open and measures the reads queued behind the `ALTER`; lint [PGA006](/pgairlock/reference/rules/pga006/) | red |
| Lock on a second table | `ADD FOREIGN KEY` | the plan requires a write series on the table and the referenced table (SHARE ROW EXCLUSIVE); PGA006 | red over budget; amber if a locked table is unobserved |
| Unique index under ACCESS EXCLUSIVE | `ADD CONSTRAINT … UNIQUE` without `USING INDEX` | the plan models it, ATK-005a and read/write stalls are required; PGA001 suggests `CREATE UNIQUE INDEX CONCURRENTLY` + `USING INDEX` | red |
| Old application breaks | rename or drop a column, a new `NOT NULL` column an old `INSERT` omits | [ATK-001](/pgairlock/reference/attacks/atk-001/) runs the previous version's queries ([lab/queries/v1](https://github.com/pgairlock/pgairlock/tree/main/lab/queries/v1)), e.g. `42703`, `23502`; lint [PGA008](/pgairlock/reference/rules/pga008/), [PGA009](/pgairlock/reference/rules/pga009/), [PGA010](/pgairlock/reference/rules/pga010/) | red |
| Data loss | undeclared `DELETE` or `UPDATE` | `rows_preserved` and `data_preserved` from counts and checksums; a declared transformation is checked, and what it leaves uncompared is listed as not checked | red (declared and held: green) |
| Irreversible change | undo file that does not restore schema or data | [ATK-004](/pgairlock/reference/attacks/atk-004/) applies V then U on a twin clone and diffs schema and data | red; inconclusive without an undo file |
| Interrupted concurrent build | cancelled `CREATE INDEX CONCURRENTLY` leaves an invalid index | [ATK-003](/pgairlock/reference/attacks/atk-003/) cancels mid-build, repairs, counts invalid indexes; lint [PGA007](/pgairlock/reference/rules/pga007/) | red |
| Statement outside the model | a `DO` block, `COMMENT ON` | listed as unknown in the plan | amber |

Lint findings print a `fix:` line with the safe alternative and never decide the verdict.

## Components

| Part | Path | What it does |
|---|---|---|
| CLI | [`cmd/pgairlock`](https://github.com/pgairlock/pgairlock/tree/main/cmd/pgairlock), [`internal/cli`](https://github.com/pgairlock/pgairlock/tree/main/internal/cli) | `lint`, `plan`, `rehearse`, `prove`, `diff`, `doctor`, `lab init`, `serve`, `mcp`, `admin`; `--json` uses one shared envelope ([CLI reference](/pgairlock/reference/cli/)) |
| Plan and lint | [`pkg/engine/plan`](https://github.com/pgairlock/pgairlock/tree/main/pkg/engine/plan), [`pkg/engine/lint`](https://github.com/pgairlock/pgairlock/tree/main/pkg/engine/lint) | per statement: operation, lock mode, touched tables, required invariants and attacks; rules PGA001, PGA006 to PGA012, each with a `bad` and a `good` fixture |
| Migration sources | [`pkg/engine/source`](https://github.com/pgairlock/pgairlock/tree/main/pkg/engine/source) | Flyway, Prisma Migrate and Drizzle Kit directories as execution scripts with each tool's transaction semantics |
| Clone, probe, rehearse | [`pkg/engine/clone`](https://github.com/pgairlock/pgairlock/tree/main/pkg/engine/clone), [`pkg/engine/probe`](https://github.com/pgairlock/pgairlock/tree/main/pkg/engine/probe), [`pkg/engine/rehearse`](https://github.com/pgairlock/pgairlock/tree/main/pkg/engine/rehearse) | fresh clones of the lab template, 10 ms probes and the lock-wait sampler, the trials and the before/after comparison |
| Attacks | [`pkg/engine/attack`](https://github.com/pgairlock/pgairlock/tree/main/pkg/engine/attack) | ATK-001, 003, 004, 005a, 005b, 006; an optional model adversary can add runs from registered templates, never remove required ones |
| Proof contract | [`schema/`](https://github.com/pgairlock/pgairlock/tree/main/schema), [`pkg/proof`](https://github.com/pgairlock/pgairlock/tree/main/pkg/proof) | JSON Schemas (proof, manifest, observation, plan, envelope) and the code that computes the verdict |
| API and console | [`internal/api`](https://github.com/pgairlock/pgairlock/tree/main/internal/api), [`web/`](https://github.com/pgairlock/pgairlock/tree/main/web), [`api/openapi.json`](https://github.com/pgairlock/pgairlock/blob/main/api/openapi.json) | REST API (OpenAPI 3.1), change requests, approvals, budgets, audit log; React console |
| MCP server | [`internal/mcp`](https://github.com/pgairlock/pgairlock/tree/main/internal/mcp) | propose-only tools for coding agents ([MCP](/pgairlock/mcp/)) |
| CI | [`action/`](https://github.com/pgairlock/pgairlock/tree/main/action), [`gitlab/`](https://github.com/pgairlock/pgairlock/tree/main/gitlab) | [GitHub Action](/pgairlock/github-action/) and [GitLab CI](/pgairlock/gitlab-ci/) component |
| Lab | [`lab/`](https://github.com/pgairlock/pgairlock/tree/main/lab) | demo template generator, lab roles, previous-version queries for ATK-001, sample workload, [failure gallery](/pgairlock/gallery/) cases |
| Agent skill | [`skills/safe-postgres-migrations`](https://github.com/pgairlock/pgairlock/tree/main/skills/safe-postgres-migrations) | teaches agents the lint → propose → rehearse → fix loop |

## How it compares

Based on each project's own documentation, linked on the page in the first column and checked 2026-12-03 (Flyway: linked here, checked 2026-11-30). "–" means we did not find it documented, or it is not a goal of the tool.

| | Static lint | Runs the migration on a clone with data | Measures read/write stalls | Attacks (old app, rollback, lock convoy) | Proof bound to inputs | Approval by a non-author; agents cannot approve | Open source |
|---|---|---|---|---|---|---|---|
| **pgairlock** | yes | yes, lab template clone | yes, 10 ms probes vs budgets | yes | yes, manifest + digest | yes | Apache-2.0 |
| [Squawk](/pgairlock/compare/squawk/) | yes | – | – | – | – | – | [Apache-2.0](https://github.com/sbdchd/squawk/blob/master/LICENSE-APACHE) |
| [strong_migrations](/pgairlock/compare/strong-migrations/) | yes, when an Active Record migration runs | – | – | – | – | – | [MIT](https://github.com/ankane/strong_migrations/blob/master/LICENSE.txt) |
| [Atlas](/pgairlock/compare/atlas/) | yes, 50+ analyzers (Atlas Pro) | `migrate test` on a dev database with test data (Atlas Pro) | lock time per statement, with limits (preview, some Teams and Enterprise customers) | – | approved declarative plans are bound to the schema state (Atlas Pro) | declarative plans can be reviewed and approved (Atlas Pro) | [Apache-2.0 core; Pro features closed](https://atlasgo.io/community-edition) |
| [pgroll](/pgairlock/compare/pgroll/) | – | executes on the target database (expand/contract) | – | keeps old and new schema versions working; rollback until the migration completes | – | – | [Apache-2.0](https://github.com/xataio/pgroll/blob/main/LICENSE) |
| [Database Lab Engine](/pgairlock/compare/database-lab-engine/) | – | yes, thin clone of production-size data | flags long-lasting locks | – | – | – | [Apache-2.0](https://github.com/postgres-ai/database-lab-engine/blob/master/LICENSE) |
| [Flyway / Redgate](https://documentation.red-gate.com/fd/check-277578869.html) | `check -code` | `check -dryrun` (Teams/Enterprise), `check -changes` (Enterprise) | – | – | – | – | Community edition Apache-2.0; check reports paid |

pgroll and pgairlock solve different steps: pgroll changes how a migration is executed in production; pgairlock produces evidence about a migration before anyone approves it.
