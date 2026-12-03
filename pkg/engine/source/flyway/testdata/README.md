# Flyway adapter fixtures

Inputs for `flyway_test.go` and `pkg/engine/rehearse/flyway_integration_test.go`. The behaviour each test expects was checked with real Flyway on 2026-12-02: image `flyway/flyway:13.13.0` (Flyway OSS 13.13.0) against PostgreSQL 17 (the lab), one scratch database per run, created and dropped:

```
docker run --rm --network container:pgairlock-lab -v "$PWD":/td:ro flyway/flyway:13.13.0 \
  -url=jdbc:postgresql://localhost:5432/<scratch> -user=postgres -password=<lab> \
  -locations=filesystem:/td/<dir> [-configFiles=/td/<conf>] -postgresql.transactional.lock=false migrate
```

| Fixture | Flyway 13.13.0 result |
|---|---|
| `cic` | V1 in a transaction; V2 `[non-transactional]`; both applied |
| `reindex` | V2 runs in a transaction and fails: SQLSTATE 25001, `REINDEX CONCURRENTLY cannot run inside a transaction block` |
| `reindex_conf` | V2 `[non-transactional]` (from `V2__reindex.sql.conf`); applied |
| `mixed` | rejected: "Detected both transactional and non-transactional statements within the same migration (even though mixed is false)" |
| `mixed` + `mixed/mixed-true.conf` | V1 `[non-transactional]`; applied |
| `group` + `group/group.conf` | rejected: "Detected both transactional and non-transactional migrations within the same migration group (even though mixed is false). First offending migration: \"2 index ledger\"" |
| `group` + `group/group-mixed.conf` | all three applied, without a transaction |
| `reindex` + `group/group.conf` | one transaction; V2 fails with 25001 and the group rolls back |
| `placeholders` (its `flyway.conf`) | applied with `${schema}`, `${table_name}` and `${flyway:filename}` substituted |
| `versions` (its `flyway.conf`, location `sql`) | order 1, 1.1, 1.9, 1.10, 2, then repeatables "a view", "b view"; `U2` not run |
| `dup` | rejected: "Found more than one migration with version 1" |

With the default `postgresql.transactional.lock=true`, `cic` does not finish: `CREATE INDEX CONCURRENTLY` waits (`Lock/virtualxid`) for Flyway's own main connection, which stays `idle in transaction` holding the advisory transaction lock. The adapter records this as an unreproduced fact (`flyway.postgresql.transactional.lock`).

Other concurrent statements, checked the same way on 2026-12-03 (V1 creates `ledger` and an index, V2 is the one statement; `statement_timeout` 20 s on the scratch database; REINDEX with `executeInTransaction=false` in its `.sql.conf`):

| V2 | Default `postgresql.transactional.lock=true` | `=false` |
|---|---|---|
| `CREATE INDEX CONCURRENTLY` | waits (`Lock/virtualxid`, blocked by the main connection) until the timeout (57014); leaves an invalid index | applied |
| `REINDEX INDEX CONCURRENTLY`, `REINDEX TABLE CONCURRENTLY` | the same wait until the timeout; leaves an invalid `_ccnew` index | applied |
| `REINDEX SCHEMA CONCURRENTLY`, `REINDEX DATABASE CONCURRENTLY` | the same wait until the timeout | applied |
| `DROP INDEX CONCURRENTLY` | applied, no wait | applied |
