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
- [ ] 2. rehearse + attacks (integration tests first)
- [ ] 3. dev command, PRs

## Progress
- parse adapter (f4379ba), plan (81fefd0), lint registry and P0 rules.
- Lint RED (rule broken on purpose, reverted):
  ```
  registry_test.go:58: PGA001: bad.sql produced no finding
  registry_test.go:61: PGA006: good.sql produced findings [{Rule:PGA006 … ACCESS EXCLUSIVE lock on public.customers without a lock_timeout set earlier in the file}]
  ```

## Decisions / open questions
- The parser adapter exposes parser-neutral facts (`parse.Statement`); `plan` never imports the parser (AGENTS.md).
- A parsed statement that the operation table does not model (e.g. `UPDATE`) is `unknown` like a parse error: the proof cannot be green.
- Statements on a table created earlier in the same file require nothing (no existing data or traffic to protect).
- Multiple ALTER TABLE subcommands: one plan statement, operations joined with `+`, strongest lock, union of requirements.
- A `wip:` commit (7a1f595) exists before the spike merge; it is superseded by f4379ba and disappears with the planned squash merge.

## Friction log
- The sandbox refuses shell commands containing module paths with "github" in some forms (heredocs, `$(…)`), so module inspection went through plain `grep` on the module cache.
