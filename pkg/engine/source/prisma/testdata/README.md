# Prisma adapter fixtures

Inputs for `prisma_test.go` and `pkg/engine/rehearse/orm_integration_test.go`, generated and checked with real Prisma on 2026-12-02 against PostgreSQL 17 (the lab), one scratch database per run, created and dropped. Prisma 7 reads the datasource from `prisma.config.ts` (`datasource.url`, `migrations.path`).

- `20261202083221_init/migration.sql` and `migration_lock.toml`: written by `prisma migrate dev --create-only --name init` (prisma 7.10.1) for a `Ledger` model.
- `20261202083225_index_account/migration.sql`: written by `prisma migrate dev --create-only --name index_account` after adding `memo String?` and `@@index([account])`, then edited by hand as Prisma's docs tell users to: `CREATE INDEX` → `CREATE INDEX CONCURRENTLY`. In `cic_alone` the `ALTER TABLE` was removed, leaving the index alone in the file.

Applied with `prisma migrate deploy`:

| Fixture | prisma 7.3.0 | prisma 7.4.0 | prisma 7.10.1 |
|---|---|---|---|
| `cic_mixed` | fails: P3018, database error 25001; `memo` not added (the file was one implicit transaction); `_prisma_migrations` row with `finished_at` null | applied (index and `memo`) | applied (index and `memo`) |
| `cic_alone` | applied | — | applied |

Not a fixture, recorded for the support boundary: with 7.10.1 a file holding `CREATE FUNCTION f() … AS $$ SELECT 1; $$;` followed by `CREATE INDEX CONCURRENTLY` was applied, so sqlparser split it (the outcome `--prisma-parse=split` declares). The adapter still rejects such files without a declaration: one observation does not show where sqlparser fails.

The lockfile formats read for the version are covered by `pkg/engine/source/npm/testdata`, trimmed from real installs of `prisma@7.10.1` (npm 11, pnpm 10, yarn 1).
