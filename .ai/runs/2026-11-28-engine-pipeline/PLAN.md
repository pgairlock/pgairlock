# engine-pipeline: plan
Issue: #57 (refinements)   Spec: `.ai/specs/2026-11-28-rehearsal.md`, `.ai/specs/2026-11-28-attacks-core.md` (branch `spec/core-specs`)   Branch: `feat/engine-pipeline` (from `feat/spike-measurement` + `feat/proof-contract`; rebase after both merge)

## Agreement (before any code)
- Goal / who benefits: `rehearse` turns one migration file into a real red/amber/green Proof computed by `proof.ComputeVerdict` from numbered observations. The DBA gets evidence; agents get a verdict they cannot talk their way around.
- Scope:
  - PR 1: `pkg/engine/parse` (go-pgquery adapter, lazy WASM, statements with lines, unknown syntax recorded, never a crash), `pkg/engine/plan` (operation table, locks, subjects, requires, no-transaction header, CONCURRENTLY-in-transaction finding), `pkg/engine/lint` (registry; PGA001, PGA006, PGA007, PGA008, PGA009; ignore directives with PGA000).
  - PR 2: `pkg/engine/rehearse` (performance trial with probes per subject, correctness trial with row counts and checksums), `pkg/engine/attack` (ATK-005a, ATK-005b, ATK-001, ATK-004 stub), proof assembly, `lab/cmd/rehearse` dev command, integration tests on the 100k fixture.
- Out of scope: product CLI (`internal/cli`), store/lease table (`internal/store`), auth/policy, web, workload generator (`lab/workload.yaml`), sampler attribution, ATK-003, adversary, PG roles `pgairlock_rehearse`/`pgairlock_attack` (runs as the lab admin; recorded in `not_checked`).
- Success criteria (checkable):
  - `TestPlan_OperationTable` covers every row of the spec table plus unknown.
  - `TestRegistry_EveryRuleHasBadAndGood` passes and fails when a rule is broken.
  - Integration: plain `CREATE INDEX` file → red; `CREATE INDEX CONCURRENTLY` no-transaction file → not red (amber per spec: ATK-003 is P1 and its absence makes CIC amber); `ADD COLUMN` without `lock_timeout` behind a long reader → red via ATK-005a; with `SET lock_timeout='50ms'` → green.
- Sources of truth: the two specs above, `schema/proof.v1.json`, `pkg/proof` (ComputeVerdict is the only judge).
- Proof that will be captured: the proof JSON summaries of the integration runs, in the PR.

## Phases
- [x] 1. parse (tests first), plan (operation table test first), lint (registry test, RED by breaking a rule)
- [x] 2. rehearse + attacks (integration tests first)
- [x] 3. dev command, PRs

## Progress
- parse adapter (f4379ba), plan (81fefd0), lint registry and P0 rules.
- Lint RED (rule broken on purpose, reverted):
  ```
  registry_test.go:58: PGA001: bad.sql produced no finding
  registry_test.go:61: PGA006: good.sql produced findings [{Rule:PGA006 … ACCESS EXCLUSIVE lock on public.customers without a lock_timeout set earlier in the file}]
  ```

- `data_preserved` predicate in `pkg/proof` (42af881): RED `different checksums: amber` (the kind had no predicate, so a required data_preserved could never be green or red).
- Attacks (d289088), rehearse (6411bad), dev command (02afc38).
- Rehearse RED: ATK-005a replaced by a stub that always says held (reverted):
  ```
  V3__col.sql: verdict red
    reason: attack ATK-005a (held, read_stall_budget.public.customer_interactions) broken: O-12 is 1496.512 ms, budget 200 ms
  rehearse_integration_test.go:138: ATK-005a = held, want broke
  ```
  The stub cannot turn the proof green: ComputeVerdict re-checks the held attack's own evidence.
- GREEN, pass^3 locally: plain index (1M) red, CIC (1M) amber (ATK-003 missing), ADD COLUMN red via ATK-005a, ADD COLUMN + `lock_timeout '50ms'` green.

## Decisions / open questions
- The parser adapter exposes parser-neutral facts (`parse.Statement`); `plan` never imports the parser (AGENTS.md).
- A parsed statement that the operation table does not model (e.g. `UPDATE`) is `unknown` like a parse error: the proof cannot be green.
- Statements on a table created earlier in the same file require nothing (no existing data or traffic to protect).
- Multiple ALTER TABLE subcommands: one plan statement, operations joined with `+`, strongest lock, union of requirements.
- Index tests run on the 1M-row template: on the 100k fixture a plain build blocks writes for ~40 ms, under the 200 ms budget, so the budget alone cannot be red there (an honest result, but not the bar).
- CIC is amber, not green, by the spec: ATK-003 is required and P1. A CIC change is never green until ATK-003 ships.
- ADD COLUMN with `SET lock_timeout = '50ms'` is green: trial stalls ~4 ms, ATK-005a held (DDL gave up with 55P03 after ~42 ms of read stall), rows and data preserved.
- The v0.1 workload is the probe series (maintainer decision): the performance trial records `workload_kind` = probes and the measured probe QPS; application workload replay is an informational `not_checked` entry.
- ATK-004 is a stub (inconclusive → amber). ATK-003 is not implemented (its requirement makes the proof amber).
- Attack fixtures are `bad.sql` / `good.sql` at the package root, like lint rules; the guard hook blocks creating `fixtures/` or `invariant*` under `pkg/engine/attack/`, and CODEOWNERS covers the whole directory. Layout to confirm with a maintainer.
- Helper sessions run as the lab admin, not `pgairlock_attack` (recorded in `not_checked`).
- A `wip:` commit (7a1f595) exists before the spike merge; it is superseded by f4379ba and disappears with the planned squash merge.

## Friction log
- The sandbox refuses shell commands containing module paths with "github" in some forms (heredocs, `$(…)`), so module inspection went through plain `grep` on the module cache.
