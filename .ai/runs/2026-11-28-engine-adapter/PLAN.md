# engine-adapter: plan
Issue: n.a. (engine track)   Spec: `.ai/specs/2026-11-28-rehearsal.md` (clone, migration execution), `.ai/security-checklist.md`   Branch: `feat/engine-adapter` (from `feat/engine-pipeline` + `origin/feat/api`)

## Agreement (before any code)
- Goal / who benefits: `pgairlock serve` lints and rehearses for real against a configured lab template, and a submitted migration can never act as the lab superuser.
- Scope:
  - `internal/engineadapter`: implements `app.Engine` (`Lint`, `Manifest`, `Rehearse`) with `pkg/engine/lint` and `pkg/engine/rehearse`; rehearsals serialized in-process.
  - `rehearse.Manifest` (deterministic inputs: files, golden schema hash from a short-lived clone, attacks and their parameters, budgets per invariant, versions) and rehearsal bound to a given manifest (files and golden hash must match; budgets overlaid by the store are the budgets judged; `manifest_sha` = the bound manifest's).
  - Least privilege (security blocker): lab roles `pgairlock_rehearse` and `pgairlock_probe` created by `pgairlock lab init` / `labgen -roles`, passwords only in the local lab config (0600). Each clone: owned by `pgairlock_rehearse` (database, public schema, relations), CONNECT revoked from PUBLIC and granted to the probe role, probe role gets `SELECT(id), UPDATE(id)` on hot tables. Migration, attack and correctness sessions connect as `pgairlock_rehearse`; probes as `pgairlock_probe`; the admin connection only creates, prepares and drops clones, holds the lease, and reads `pg_stat_activity` / `pg_stat_progress_create_index` for synchronization.
  - `serve` uses the real engine when `PGAIRLOCK_LAB_DSN` is set (template `PGAIRLOCK_LAB_TEMPLATE`, queries `PGAIRLOCK_LAB_QUERIES`, roles from `PGAIRLOCK_LAB_CONFIG`); it refuses to start with a lab DSN but no roles; without a DSN it keeps `UnavailableEngine`.
- Out of scope: the state-DB lease table, revoking CONNECT on databases other than the clone (shared lab; noted below), ATK-003, ATK-004.
- Success criteria (checkable): `TestManifestThenRehearseIsBoundAndGreen`, `TestOverlaidBudgetIsUsed`, `TestRehearseRefusesAManifestForOtherFiles`, `TestRehearse_MigrationRunsWithLeastPrivilege` (six escapes fail with 42501, nothing changes outside the clone), `TestRehearse_SessionsUseLabRoles`, `TestEnsureRolesLeastPrivilege`, `TestLabInit_BuildsTemplateAndRoles`, `TestServeEngineFromEnv`.
- Proof that will be captured: RED/GREEN output below.

## Progress
- Merge of `origin/feat/api` (8a0fb35): go.mod; `api/openapi.json` regenerated (the merged proof types add `statements[].file` and keep observation values as JSON literals, which huma renders as a string); `FakeEngine` binds example statements to the renamed files (the newer proof contract makes an unknown file amber); `internal/store/fixture_test.go` uses `proof.Number` for observation values (integration build was broken by the newer proof types).
- Adapter tests first (build failed: no `engineadapter`), then GREEN.
- Least-privilege RED, before the roles existed (migration ran as the admin):
  ```
  V9__copy_to_program.sql: verdict amber        (COPY TO PROGRAM ran)
  V9__alter_system.sql: verdict amber           (ALTER SYSTEM ran)
  rehearse_integration_test.go:233: ALTER SYSTEM reached the server configuration
  V8__who.sql: … SQLSTATE P0001: migration runs as postgres/postgres
  ```
  The test cleanup reset the setting (`ALTER SYSTEM RESET log_min_duration_statement`).
- GREEN: every escape fails with SQLSTATE 42501 (`permission denied to COPY to or from an external program`, `permission denied to create extension "dblink"`, `permission denied to set parameter "log_min_duration_statement"`, `must be owner of database pgairlock_golden_it`, `permission denied to set role "postgres"`, `permission denied for function pg_read_file`); the proofs are red; the golden template, server config and maintenance database are unchanged.

## Decisions / open questions
- CONNECT is revoked from PUBLIC only on the clone. Revoking it on `postgres` or other databases of the shared lab could break other tracks; the lab roles get no privilege there, and SQL cannot switch databases without an untrusted extension (denied).
- The rehearse role, as clone owner, may create trusted extensions inside the clone; untrusted ones are denied.
- The admin connection still reads `pg_stat_activity` and `pg_stat_progress_create_index` (read-only, no user SQL) to synchronize attacks; giving the rehearse role `pg_read_all_stats` would widen it instead.
- Objects other than schemas and relations keep the template owner (the lab template has none).
