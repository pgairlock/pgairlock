# Drizzle adapter fixtures

Inputs for `drizzle_test.go` and `pkg/engine/rehearse/orm_integration_test.go`, generated and checked on 2026-12-02 with drizzle-kit 0.31.11, drizzle-orm 0.45.4, pg 8.23.1 and postgres 3.4.10 against PostgreSQL 17 (the lab), one scratch database per run, created and dropped.

`cic/drizzle` was written by `drizzle-kit generate` (dialect `postgresql`, `out: ./drizzle`): `--name init` for a `ledger` table, then `--name index_account` after adding a `memo` column and `index("ledger_account_idx").on(t.account).concurrently()`, so the `CREATE INDEX CONCURRENTLY` is drizzle-kit's own output. The `meta/*_snapshot.json` files are left out (the migrator does not read them). `cic/package.json` and `cic/package-lock.json` are trimmed from the generating project to the packages the adapter reads.

| Run | Result |
|---|---|
| `drizzle-kit migrate` (driver `pg`) | exit 1; server log `CREATE INDEX CONCURRENTLY cannot run inside a transaction block`; nothing applied, no history row (one transaction for the run) |
| drizzle-orm `migrate()` with `node-postgres` | fails, 25001 |
| drizzle-orm `migrate()` with `postgres-js` | fails, 25001 |
| a chunk with two statements and no breakpoint (`ALTER TABLE …; CREATE INDEX …;`), `node-postgres` and `postgres-js` | applied, both statements (one simple-protocol call each: postgres-js uses the simple protocol for a query without parameters) |
