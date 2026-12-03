# Migration tools on PostgreSQL: layout, statement splitting, transaction semantics, history, offline SQL

Checked 2026-12-01. Each claim cites official docs or source at a pinned commit. I read the source from shallow clones of the release tags listed below. "Undocumented" means I found nothing in the official docs; where possible the source that decides the behaviour is cited instead.

| Tool | Version checked | Source commit used for permalinks |
|---|---|---|
| Flyway (open source / Community) | `flyway-13.13.0` (released 2026-11-19) | `flyway/flyway@106acda188f75d033976f0eb41025de376667122` (the docs live in the same repo under `documentation/`) |
| Prisma ORM / Migrate | `prisma@7.10.1` (npm `prev` tag) + `prisma-engines@7.10.1`; also a short look at Prisma 8 (npm `latest` = `8.0.0-rc.36`) | `prisma/prisma@97ea359250335c1a174504c9b2b7e5fe030ab937`, `prisma/prisma-engines@d1b3f377ca835d73fd50954a5e22128b9ebdd6b8`, docs `prisma/docs@83fa2560cc69229579b390813fccbbbd41c27398` |
| Drizzle | `drizzle-orm@0.45.4` / `drizzle-kit@0.31.11` (latest stable); also `v1.0.0-rc.6` | `drizzle-team/drizzle-orm@eab8bedbb65d5429c54e612ddbd88aa23091d398`, v1 rc: `@f163324decffcc67b47c6f3dda43ca7bb5aaec49`, docs `drizzle-team/drizzle-orm-docs@5b71f3f0549139e0931e2d0fb8e13ec99b8821f9` |
| Django | `6.1.3` | `django/django@f16e25dcb9fe55734ba4ea2b00ac34405b7df74a` (docs in `docs/`) |
| Alembic | `1.20.1` (`rel_1_20_1`) | `sqlalchemy/alembic@47da01c856027876f4022b2da721a4edd6b4a0db` |
| MikroORM | `v7.2.13` (2026-11-27) | `mikro-orm/mikro-orm@0b67de86038ebf519f3fd8521f70d07bdbd5390e` (docs in `docs/docs/`) |
| golang-migrate | `v4.20.1` | `golang-migrate/migrate@504568a3cbd23b8754760f55a3d89aec1b0c4963` |
| dbmate | `v2.38.2` | `amacneil/dbmate@b68b1109abfc196e8d34f636bc75b946083043a4` |

URL prefixes used below:
- `F` = https://github.com/flyway/flyway/blob/106acda188f75d033976f0eb41025de376667122
- `PE` = https://github.com/prisma/prisma-engines/blob/d1b3f377ca835d73fd50954a5e22128b9ebdd6b8
- `P` = https://github.com/prisma/prisma/blob/97ea359250335c1a174504c9b2b7e5fe030ab937
- `PD` = https://github.com/prisma/docs/blob/83fa2560cc69229579b390813fccbbbd41c27398/apps/docs/content/docs
- `D` = https://github.com/drizzle-team/drizzle-orm/blob/eab8bedbb65d5429c54e612ddbd88aa23091d398
- `D1` = https://github.com/drizzle-team/drizzle-orm/blob/f163324decffcc67b47c6f3dda43ca7bb5aaec49
- `DD` = https://github.com/drizzle-team/drizzle-orm-docs/blob/5b71f3f0549139e0931e2d0fb8e13ec99b8821f9/src/content/docs
- `DJ` = https://github.com/django/django/blob/f16e25dcb9fe55734ba4ea2b00ac34405b7df74a
- `A` = https://github.com/sqlalchemy/alembic/blob/47da01c856027876f4022b2da721a4edd6b4a0db
- `M` = https://github.com/mikro-orm/mikro-orm/blob/0b67de86038ebf519f3fd8521f70d07bdbd5390e
- `GM` = https://github.com/golang-migrate/migrate/blob/504568a3cbd23b8754760f55a3d89aec1b0c4963
- `DB` = https://github.com/amacneil/dbmate/blob/b68b1109abfc196e8d34f636bc75b946083043a4

PostgreSQL rule that several tools depend on: when one simple-protocol Query message contains several statements, PostgreSQL runs them as a single implicit transaction unless the text contains explicit transaction commands. So `CREATE INDEX CONCURRENTLY` fails if anything else is in the same message. Source: https://www.postgresql.org/docs/current/protocol-flow.html#PROTOCOL-FLOW-MULTI-STATEMENT. golang-migrate states the same thing in its own docs (`GM/database/postgres/README.md#multi-statement-mode`). Go `lib/pq` uses the simple protocol for `Exec` with no arguments (`https://github.com/lib/pq/blob/v1.12.3/conn.go#L956-L958`), and both dbmate and golang-migrate use `lib/pq`.

---

## 1. Flyway (open source, 13.13.0)

### 1.1 On-disk layout
- **Default location:** `db/migration`, scanned recursively. Defaults: prefix `V`, repeatable prefix `R`, separator `__`, suffix `.sql`, encoding UTF-8. Source: `F/flyway-core/src/main/java/org/flywaydb/core/internal/configuration/models/FlywayModel.java#L45-L95`.
- **Name forms:** versioned files are `prefixVERSIONseparatorDESCRIPTIONsuffix`, for example `V1.1__desc.sql` (`F/flyway-core/src/main/java/org/flywaydb/core/internal/resource/ResourceNameParser.java#L38`). Repeatable files have no version: `R__desc.sql`.
- **Version parsing:** `_` in the version is treated as `.` (`F/flyway-core/src/main/java/org/flywaydb/core/api/MigrationVersion.java#L104`). Versions are then compared numerically by part, not lexically.
- **Repeatable migrations:** re-applied every time their checksum changes (`F/documentation/Reference/Tutorials/Tutorial - Repeatable Migrations.md`, line 18).
- **Per-script config:** `<migration file>.conf`, for example `V2__x.sql.conf`. It accepts `executeInTransaction`, `encoding`, `placeholderReplacement` and `shouldExecute` (Teams only) (`F/documentation/Reference/Script Configuration.md`; parser in `F/flyway-core/src/main/java/org/flywaydb/core/internal/sqlscript/SqlScriptMetadata.java#L38-L56`).
- **No journal or lock file on disk.** Concurrency uses a PostgreSQL advisory lock (see 1.3).
- **Undo:** `U<version>__desc.sql` files. Undo is Teams/Enterprise only (`F/documentation/Reference/Commands/Undo.md`, which includes `teams.html`; `F/documentation/Reference/Configuration/Flyway Namespace/Flyway Undo SQL Migration Prefix Setting.md`). Community has no down migrations.
- **Java migrations:** `V1__x.java` (extends `BaseJavaMigration`) also exist. They decide their own transaction mode through `canExecuteInTransaction()` (`F/flyway-core/src/main/java/org/flywaydb/core/api/migration/BaseJavaMigration.java#L103`).

### 1.2 Statement splitting
- **Parser:** a dialect-aware tokenizer, `PostgreSQLParser`. It splits on `;` and handles strings, comments, `$tag$` dollar quotes, `BEGIN ATOMIC … END` blocks and `COPY … FROM STDIN` data blocks ending in `\.`. Source: `F/flyway-database/flyway-database-postgresql/src/main/java/org/flywaydb/database/postgresql/PostgreSQLParser.java#L50-L131` and `#L170-L183`.
- **Supported syntax (docs):** "Standard SQL syntax with statement delimiter ;", `$$` function bodies, and `COPY ... FROM STDIN` (`F/documentation/Reference/Database Driver Reference/PostgreSQL Database.md`, "SQL Script Syntax").
- **Placeholders:** default prefix `${`, suffix `}`, separator `:`; script placeholders use `FP__name__` (`FlywayModel.java#L53-L58`).
  - Built-in names, used as `${flyway:<name>}`: `defaultSchema`, `user`, `database`, `timestamp`, `filename`, `workingDirectory`, `table`, `environment` (`F/flyway-core/src/main/java/org/flywaydb/core/internal/parser/ParsingContext.java#L39-L46`).
  - An unknown placeholder is an error: "No value provided for placeholder" (`F/flyway-core/src/main/java/org/flywaydb/core/internal/parser/PlaceholderReplacingReader.java#L197-L201`).
  - Replacement can be turned off per script with `placeholderReplacement=false` in the `.conf` file.

### 1.3 Transaction semantics on PostgreSQL
- **Default:** one transaction per migration. `executeInTransaction` defaults to `true` (`F/documentation/Reference/Configuration/Flyway Namespace/Flyway Execute In Transaction Setting.md`) and `group` defaults to `false` (`FlywayModel.java#L52,L83`).
  - With `group=false`, `migrateGroup` puts exactly one pending migration in each "group" (`F/flyway-core/src/main/java/org/flywaydb/core/internal/command/DbMigrate.java#L266-L289`).
  - That group runs inside `ExecutionTemplateFactory.createExecutionTemplate(...)` (a transaction) when transactional (`DbMigrate.java#L317-L330`).
- **`group=true`:** every pending migration goes into one transaction (`Flyway Group Setting.md`; `DbMigrate.java#L103-L108`). Docs: "If executeInTransaction is set to false, this parameter will have no impact."
- **Statement classification:** the parser marks each statement transactional or non-transactional. On PostgreSQL these are non-transactional:
  - `CREATE|DROP DATABASE|TABLESPACE|SUBSCRIPTION`
  - `ALTER SYSTEM`
  - `(CREATE|DROP)( UNIQUE)? INDEX CONCURRENTLY`
  - `REINDEX( VERBOSE)? (SCHEMA|DATABASE|SYSTEM)`
  - `VACUUM`
  - `DISCARD ALL`
  - `ALTER TYPE … ADD VALUE`, but only when the server is below version 12

  Source: `PostgreSQLParser.java#L34-L43` and `#L146-L168`. Anything else counts as transactional. Note the gaps: `REINDEX … CONCURRENTLY` on a table or index and `ALTER TABLE … DETACH PARTITION … CONCURRENTLY` are not in the list (see Open questions).
- **Mixed statements in one script:**
  - With `mixed=false` (the default), a script that has both transactional and non-transactional statements throws "Detected both transactional and non-transactional statements … (even though mixed is false)". The exception is a script whose `.conf` sets `executeInTransaction` explicitly (`F/flyway-core/src/main/java/org/flywaydb/core/internal/sqlscript/ParserSqlScript.java#L75-L104`).
  - With `mixed=true`, the whole script runs without a transaction (`ParserSqlScript.java#L182-L192`: `return !nonTransactionalStatementFound && …isExecuteInTransaction()`). Docs: "Enabling this automatically causes the entire affected migration to be run without a transaction" (`Flyway Mixed Setting.md`).
  - A script made only of non-transactional statements (for example a lone `CREATE INDEX CONCURRENTLY`) is non-transactional automatically, without `mixed`.
- **Per-script opt-out:** `executeInTransaction=false` in `V…sql.conf` (`ParserSqlScript.java#L182-L187`).
- **Group plus non-transactional migrations:** with `group=true` and `mixed=false`, a group that contains both kinds of migration throws "Detected both transactional and non-transactional migrations within the same migration group". With `mixed=true`, the entire group runs without a transaction (`executeGroupInTransaction &= inTransaction`) (`DbMigrate.java#L363-L394`).
- **Two JDBC connections on PostgreSQL** (`useSingleConnection()` is false; `F/flyway-core/src/main/java/org/flywaydb/core/internal/database/base/Database.java#L298-L328`):
  - The **main** connection holds the advisory lock and writes `flyway_schema_history` (`JdbcTableSchemaHistory.java#L94`, `#L174-L178`).
  - A separate **migration** connection runs the user SQL (`DbMigrate.java#L82,L408`).
  - So the history row is not committed in the same transaction as the migration's DDL.
- **Advisory lock:** by default `flyway.postgresql.transactional.lock=true`, which uses `pg_try_advisory_xact_lock` inside a transaction on the main connection. With `false` it uses session-level `pg_try_advisory_lock` (`F/flyway-database/flyway-database-postgresql/src/main/java/org/flywaydb/database/postgresql/PostgreSQLAdvisoryLockTemplate.java#L57-L110`). Docs: "This should be set to `false` for statements such as `CREATE INDEX CONCURRENTLY`" (`F/documentation/Reference/Configuration/Flyway Namespace/Flyway PostgreSQL Namespace/Flyway PostgreSQL Transactional Lock Setting.md`).
- **Default schema** (`defaultSchema`, else `schemas[0]`, else the connection's current schema): before each migration Flyway puts it first in the migration connection's search path (`DbMigrate.java` `doMigrateGroup`, `F/flyway-database/flyway-database-postgresql/src/main/java/org/flywaydb/database/postgresql/PostgreSQLConnection.java` `changeCurrentSchemaTo`). Checked on 2026-12-03 with `flyway/flyway:13.13.0` on PostgreSQL 17, server log of scratch databases:
  - It sends `SELECT set_config('search_path', $1, false)` with `"app","$user", public`: the path the connection started with is kept behind the schema. It is sent inside the migration's transaction, again for every migration (also inside one `group=true` transaction), so a `SET search_path` in a migration does not reach the next one.
  - It sends nothing when the starting path is the schema or begins with `app,`. The starting path is restored once, when the connection closes.
  - A missing schema is created first on the main connection (`CREATE SCHEMA "app"`). With `createSchemas=false` the run fails with SQLSTATE 3F000.
  - `public` is treated the same way (`"public","$user", public`).
- **Failure:** if a migration fails without a transaction, Flyway inserts a history row with `success=false` and logs "Please restore backups…" (`DbMigrate.java#L341-L357`).

#### Concurrent statements under the default lock (checked 2026-12-03, #296)
flyway/flyway:13.13.0 against PostgreSQL 17.12, one scratch database per run: V1 creates `ledger` and an index, V2 is the one statement, `statement_timeout` 20 s. The REINDEX cases set `executeInTransaction=false` in the script's `.sql.conf`.

| V2 | Default `postgresql.transactional.lock=true` | `=false` |
|---|---|---|
| `CREATE INDEX CONCURRENTLY` | waits (`Lock/virtualxid`, blocked by the main connection) until the timeout (57014); leaves an invalid index | applied |
| `REINDEX INDEX CONCURRENTLY`, `REINDEX TABLE CONCURRENTLY` | the same wait until the timeout; leaves an invalid `_ccnew` index | applied |
| `REINDEX SCHEMA CONCURRENTLY`, `REINDEX DATABASE CONCURRENTLY` | the same wait until the timeout | applied |
| `DROP INDEX CONCURRENTLY` | applied, no wait | applied |

### 1.4 History
- **Table:** `flyway_schema_history` by default (setting `flyway.table`), placed in the default schema (`Flyway Table Setting.md`).
- **Columns:** `installed_rank INT` (primary key), `version VARCHAR(50)`, `description`, `type`, `script`, `checksum INTEGER`, `installed_by`, `installed_on`, `execution_time`, `success BOOLEAN`. Index on `success`. Source: `F/flyway-database/flyway-database-postgresql/src/main/java/org/flywaydb/database/postgresql/PostgreSQLDatabase.java#L63-L93`.
- **Pending versioned migrations:** resolved versions that are not applied successfully. Versions below the current version are applied only with `outOfOrder` (`DbMigrate.java#L270-L278`).
- **Pending repeatable migrations:** those whose checksum differs from the latest applied row.

### 1.5 Plain SQL without a database
Not needed for SQL migrations, because the files are SQL. Placeholders must still be resolved, and some built-ins (`${flyway:user}`, `${flyway:database}`) come from the live connection (`ParsingContext.java`). Dry-run output (`flyway.dryRunOutput`) is a Teams feature (`F/documentation/Reference/Configuration/Flyway Namespace/Flyway Dry Run Output Setting.md`). Java migrations cannot be rendered to SQL.

---

## 2. Prisma Migrate

**Version warning:** on 2026-12-01 npm's `latest` tag for `prisma` is `8.0.0-rc.36`, and `7.10.1` is tagged `prev` (`npm view prisma dist-tags`). Prisma 8 replaces Prisma Migrate with a different system. Section 2A covers Prisma 7 (the classic `prisma/migrations/*/migration.sql`) in depth. Section 2B covers Prisma 8 from the docs only.

### 2A. Prisma 7.10.1

#### 2A.1 On-disk layout
- **Directory:** `prisma/migrations/<name>/migration.sql`, plus `prisma/migrations/migration_lock.toml`, which records the provider (`PE/schema-engine/connectors/schema-connector/src/migrations_directory.rs#L1-L18`).
- **Reading and order:** the CLI reads every subdirectory, reads `migration.sql`, and sorts by directory name with `localeCompare`, not strict byte order (`P/packages/migrate/src/utils/listMigrations.ts#L20-L71`). Generated names are `YYYYMMDDHHMMSS_name`.
- **Down migrations:** none in the format. The docs tell users to generate `down.sql` with `prisma migrate diff --script` and run it with `prisma db execute --file ./down.sql`. That file is not read by `migrate deploy` (`PD/orm/v7/prisma-migrate/workflows/generating-down-migrations.mdx`, lines 11-125).

#### 2A.2 Statement splitting
- **Engine used:** `prisma migrate` uses the native schema-engine binary (`SchemaEngineCLI`, `P/packages/migrate/src/Migrate.ts#L48-L52`).
- **Splitting:** on PostgreSQL the native connector splits `migration.sql` into statements with the `sqlparser` crate (`PostgreSqlDialect`) and sends each one as a separate `simple_query` (`PE/schema-engine/connectors/sql-schema-connector/src/flavour/postgres/connector/native/mod.rs#L150-L160`, splitter `#L240-L299`).
- **Parse failure:** if `sqlparser` cannot parse the script, the whole script goes out as one `simple_query` "to make sure we do not break any existing behavior" (`#L290-L298`).
- **History of this change:** splitting arrived in prisma-engines PR #5767, "support CREATE INDEX CONCURRENTLY in migrations", commit `57b675f79c` on 2026-02-11. By GitHub tag comparison it is in tag 7.4.0 and later.
- **No placeholders.**
- **Driver-adapter path:** the WASM / driver-adapter path (`@prisma/adapter-pg`, `executeScript`) splits naively on `;`, with a code comment saying "FIXME: there's no guarantee that the semicolon is between statements" (`P/packages/adapter-pg/src/pg.ts#L245-L256`). It is used by the WASM schema engine (`PE/.../postgres/connector/wasm/mod.rs#L89-L95`), not by `prisma migrate` in 7.10.1.

#### 2A.3 Transaction semantics (PostgreSQL)
- **Not documented.** The v7 Migrate docs say nothing about transactions.
- **What the code does in 7.4.0+:**
  - No transaction from Prisma. Each statement is its own simple query, so each one autocommits (`native/mod.rs#L153-L159`, code comment: "the Postgres simple protocol automatically wraps the script in a transaction, which is sometimes undesirable (e.g. … `CREATE INDEX CONCURRENTLY`)").
  - A migration that fails halfway leaves its earlier statements applied.
  - The only way to make a migration atomic is to write `BEGIN; … COMMIT;` in `migration.sql`. This is undocumented; I inferred it from the code.
- **Before 7.4.0:** the whole file was a single simple query, so it ran as one implicit transaction and `CREATE INDEX CONCURRENTLY` failed whenever the file had other statements. The same implicit-transaction behaviour still applies in 7.10.1 when `sqlparser` cannot parse the file.
- **Opt-out:** there is no per-migration setting.
- **Run structure:** migrations are applied one at a time:
  1. `record_migration_started`
  2. `apply_script`
  3. `record_successful_step`
  4. `record_migration_finished`

  On error, `record_failed_step` stores the logs (`PE/schema-engine/commands/src/commands/apply_migrations.rs#L52-L92`). The history writes are separate statements outside any migration transaction.
- **Lock:** a session advisory lock, `SELECT pg_advisory_lock(72707369)` (`PE/schema-engine/connectors/sql-schema-connector/src/flavour/postgres.rs#L373-L382`).

#### 2A.4 History
- **Table:** `_prisma_migrations`, with columns `id VARCHAR(36)` (primary key), `checksum VARCHAR(64)`, `finished_at`, `migration_name VARCHAR(255)`, `logs`, `rolled_back_at`, `started_at`, `applied_steps_count` (`PE/.../flavour/postgres.rs#L524-L533`).
- **Pending:** directories whose name matches no row with `rolled_back_at IS NULL` (`apply_migrations.rs#L36-L45`).
- **Failed migrations block the run:** a row with `finished_at IS NULL AND rolled_back_at IS NULL` stops `deploy` (`apply_migrations.rs#L107-L136`). Docs: "`prisma migrate status` … compare … entries in the `_prisma_migrations` table" (`PD/cli/v7/migrate/status.mdx#L9`).

#### 2A.5 Offline SQL
The migrations are already SQL. `prisma migrate diff --script` generates SQL from schemas without applying it (`PD/orm/v7/prisma-migrate/workflows/generating-down-migrations.mdx`).

### 2B. Prisma 8 (RC; docs only, not verified in source)
- **Layout:** `migrations/app/<timestamp>_<name>/` containing `migration.ts` (TypeScript class), `ops.json` (what is actually executed) and `migration.json` (history links using contract hashes), plus `migrations/snapshots/` (`PD/orm/migrations/how-migrations-work.mdx#L64-L98`).
- **Execution:** "ops.json is what `db migrate` actually runs, never migration.ts" (line 87). Each operation has pre- and post-checks (lines 108-112).
- **Transactions:** "On PostgreSQL … The whole run is one transaction" (`PD/orm/migrations/applying-a-migration.mdx#L129`). "There is no `CONCURRENTLY` option, because one `npx prisma db migrate` run is one transaction" (`PD/orm/reference/migration-api.mdx#L244`).
- **History:** a "marker" recording the contract state replaces `_prisma_migrations`. The marker's table or schema name is not documented in the pages I read.
- **Offline view:** `prisma migration show <dir>` prints operations and SQL and "is offline. It does not consult the database" (`PD/cli/migration-show.mdx#L9-L11`).

---

## 3. Drizzle (drizzle-kit 0.31.11 `migrate` + drizzle-orm 0.45.4 migrator)

### 3.1 On-disk layout (0.x stable)
- **Files:** `<out>/<tag>.sql`, plus `<out>/meta/_journal.json` and `<out>/meta/<prefix>_snapshot.json`.
- **Journal entries:** `{idx, version, when: +new Date(), tag, breakpoints}`. `when` is a timestamp in milliseconds (`D/drizzle-kit/src/cli/commands/migrate.ts#L1356-L1436`).
- **Tag prefix:** controlled by `migrations.prefix`, default `index`, so `0000_<random_name>` (`D/drizzle-kit/src/cli/validations/common.ts#L75-L100`).
- **Order:** the migrator reads `meta/_journal.json`, which must exist, and processes `journal.entries` in array order, reading `<tag>.sql` for each (`D/drizzle-orm/src/migrator.ts#L22-L60`). It does not list the directory.
- **Down migrations:** none.
- **Drizzle v1 (rc.6), different layout:**
  - `<out>/<YYYYMMDDHHMMSS>_<name>/migration.sql` plus `snapshot.json`, with no journal (`DD/pg/drizzle-kit-generate.mdx#L31-L60`).
  - The migrator rejects old folders with an error telling you to run `drizzle-kit up`.
  - It sorts subdirectories by name with `localeCompare` and takes millis from the first 14 characters (`D1/drizzle-orm/src/migrator.ts#L41-L80`).
  - The docs site at the commit above already describes the v1 layout.

### 3.2 Statement splitting
- **Breakpoints:** `query.split('--> statement-breakpoint')`, with no other parsing (`D/drizzle-orm/src/migrator.ts#L43`). The journal's `breakpoints` flag is read into `bps` but the PostgreSQL migrator ignores it. drizzle-kit writes the marker between statements when `breakpoints` is true, which is the default (`D/drizzle-kit/src/cli/commands/utils.ts#L210`, `migrate.ts#L1354,L1416`).
- **Without breakpoints:** a file with no breakpoints is sent as a single `execute`. Inside the run's transaction this is harmless for ordinary DDL.
- **Docs on breakpoints:** they exist for "databases that do not support multiple DDL alternation statements in one transaction (MySQL and SQLite)" (`DD/drizzle-config-file.mdx#L717-L723`).
- **Hash:** SHA-256 of the raw file.
- **No placeholders.**

### 3.3 Transaction semantics (PostgreSQL)
- **Not documented** in the migrate docs (`DD/pg/drizzle-kit-migrate.mdx`).
- **Code: one transaction for the whole run.** `session.transaction(async tx => { for each migration … for each stmt tx.execute(stmt); insert into history })` (`D/drizzle-orm/src/pg-core/dialect.ts#L73-L112`). Any failure rolls back every migration in that run.
- **Opt-out:** none. There is no per-migration setting, so `CREATE INDEX CONCURRENTLY` always fails on transactional drivers.
- **drizzle-kit migrate:** calls the same drizzle-orm migrators, `node-postgres`, `postgres-js`, `neon-serverless`, `vercel-postgres`, `pglite`, `aws-data-api` (`D/drizzle-kit/src/cli/connections.ts#L57-L483`).
- **Driver exception:** `neon-http` runs statements one by one with no transaction and inserts history rows after all statements. Its source comment says: "The Neon HTTP driver does not support transactions…no rollback" (`D/drizzle-orm/src/neon-http/migrator.ts`).
- **v1 rc:** still "in one transaction (or the driver's equivalent)". Modes are `transaction` (default), `batch` (neon-http) and `execute` (xata-http, one by one) (`D1/drizzle-orm/src/up-migrations/pg-program.ts#L155-L160`, `D1/drizzle-orm/src/up-migrations/pg.ts#L8-L14`).

### 3.4 History
- **Table:** `drizzle.__drizzle_migrations (id SERIAL PK, hash text NOT NULL, created_at bigint)`. Schema and table are configurable through `migrations.schema` and `migrations.table` (`dialect.ts#L74-L86`; docs `DD/pg/drizzle-kit-migrate.mdx#L80-L97`).
- **Pending, 0.x:** a migration is pending if `lastDbMigration.created_at < migration.folderMillis`, where `lastDbMigration` is the row with the largest `created_at`. The comparison uses the journal's `when`, not the hash (`dialect.ts#L88-L100`). A migration whose `when` is lower than the latest applied one is silently skipped, which matters after branch merges.
- **Pending, v1 rc:** adds columns `name text` and `applied_at timestamptz` and backfills names. Pending means `name` is not among the DB names (`D1/drizzle-orm/src/migrator.utils.ts#L20-L30`).

### 3.5 Offline SQL
Not applicable: the files are SQL. Split them on `--> statement-breakpoint`.

---

## 4. Django migrations (6.1.3)

### 4.1 On-disk layout
- **Files:** `<app>/migrations/NNNN_name.py` (a Python package with `__init__.py`). Each defines `class Migration` with `dependencies`, optional `run_before`, `replaces` (squashed migrations), `initial`, `atomic` and `operations`.
- **Order:** the dependency graph decides order, not file names (`DJ/docs/howto/writing-migrations.txt#L239-L270`).
- **Module path:** can be overridden with `MIGRATION_MODULES` (`DJ/docs/topics/migrations.txt#L43`).
- **Reverse migrations:** live in the same file. Operations reverse themselves, `RunSQL(reverse_sql=…)`, `RunPython(reverse_code=…)`, and `migrate <app> <earlier>` unapplies.
- **No lock or journal file.**

### 4.2 Statement splitting
- **Generated SQL:** operations produce SQL through the schema editor, one `cursor.execute` per generated statement.
- **`RunSQL` with a string:** split with `sqlparse.split` after stripping comments (`DJ/django/db/migrations/operations/special.py#L125-L139` and `DJ/django/db/backends/base/operations.py#L358-L371`).
- **`RunSQL` with a list:** each element is executed as given, optionally as a `(sql, params)` pair.
- **No placeholders**, apart from `%s` params in `RunSQL` lists.

### 4.3 Transaction semantics (PostgreSQL)
- **Default:** one transaction per migration. Docs: "all migration operations will run inside a single transaction by default" (`DJ/docs/topics/migrations.txt#L254-L262`).
  - Code: `connection.schema_editor(atomic=migration.atomic)`, and `atomic_migration = can_rollback_ddl and atomic` (`DJ/django/db/migrations/executor.py#L253-L259`; `DJ/django/db/backends/base/schema.py#L162-L178`).
  - The `django_migrations` row is recorded inside the same `schema_editor` block, so inside the transaction, unless deferred SQL exists. Deferred SQL runs at block exit, still inside the transaction (`executor.py#L253-L261`, `schema.py#L174-L178`).
- **No whole-run transaction:** each migration commits on its own.
- **Opt-out:** `atomic = False` on the `Migration` class. Then "all operations are run without a transaction". `RunPython` / `RunSQL` with `atomic=True`, or explicit `transaction.atomic()`, wraps individual parts (`DJ/docs/howto/writing-migrations.txt#L183-L222`; code `DJ/django/db/migrations/migration.py#L120-L131`).
- **`CREATE INDEX CONCURRENTLY`:**
  - `django.contrib.postgres.operations.AddIndexConcurrently` / `RemoveIndexConcurrently` raise `NotSupportedError` "(set atomic = False on the migration)" when run inside an atomic block (`DJ/django/contrib/postgres/operations.py#L114-L126`; docs `DJ/docs/ref/contrib/postgres/operations.txt#L229-L252`).
  - A raw `RunSQL("CREATE INDEX CONCURRENTLY …")` in an atomic migration fails in PostgreSQL itself.
- **Recording for non-atomic migrations:** the row is written after all operations succeed, in autocommit (`executor.py#L258-L261`). A partial failure leaves the earlier operations applied and no row.

### 4.4 History
- **Table:** `django_migrations` (`id`, `app VARCHAR(255)`, `name VARCHAR(255)`, `applied`) (`DJ/django/db/migrations/recorder.py#L33-L40`). "Having a row in the table always means a migration is applied."
- **Pending:** graph nodes `(app, name)` without a row. Squashed `replaces` count as applied when all replaced migrations are applied (`executor.py`, `migration_plan` at L22).

### 4.5 Offline SQL: `sqlmigrate`
- **Command:** `manage.py sqlmigrate app_label migration_name [--backwards] [--database]`.
- **Needs a database:** docs: "This requires an active database connection, which it will use to resolve constraint names; this means you must generate the SQL against a copy of the database you wish to later apply it on." (`DJ/docs/ref/django-admin.txt#L1211-L1229`).
- **BEGIN/COMMIT:** printed only when `migration.atomic and connection.features.can_rollback_ddl` (`DJ/django/core/management/commands/sqlmigrate.py#L71-L75`).
- **How SQL is collected:** with `collect_sql=True` (`DJ/django/db/migrations/loader.py#L413-L432`).
  - Operations with `reduces_to_sql = False`, such as `RunPython`, appear only as the comment `-- THIS OPERATION CANNOT BE WRITTEN AS SQL`.
  - Params are inlined with `quote_value` (`DJ/django/db/migrations/migration.py#L103-L114`; `DJ/django/db/backends/base/schema.py#L182-L208`).
- **Faithfulness:** the output is not a faithful substitute for running the migration when `RunPython` is present. It also does not show per-operation `atomic=True` wrappers inside non-atomic migrations.

---

## 5. Alembic (1.20.1)

### 5.1 On-disk layout
- **Files:** `<script_location>/versions/<rev>_<slug>.py` by default (`file_template = "%(rev)s_%(slug)s"`, configurable, can include dates and subdirectories) (`A/alembic/script/base.py#L46`; `A/docs/build/tutorial.rst#L159-L161,L350`).
- **Order:** `revision` / `down_revision` (and `depends_on`, branches) form a DAG that decides order. File names do not.
- **Downgrade:** `downgrade()` in the same file.
- **`env.py` controls execution:** it is user code that decides transaction and offline behaviour. The templates are at `A/alembic/templates/generic/env.py#L29-L75`.

### 5.2 Statement splitting
None. Each `op.*` call becomes one statement. `op.execute("…")` passes its string to the connection as one execute. A string with several statements reaches the DBAPI unchanged. That works on psycopg2 because it has no bind parameters; behaviour on psycopg3 is undocumented. No placeholders.

### 5.3 Transaction semantics (PostgreSQL)
- **Default: one transaction for the whole run.** PostgreSQL has `transactional_ddl = True` (`A/alembic/ddl/postgresql.py#L79`), and `transaction_per_migration` defaults to `False` (`A/alembic/runtime/environment.py#L419,L493-L495`: "if True, nest each migration script in a transaction rather than the full series of migrations to run").
  - The template wraps the run in `with context.begin_transaction(): context.run_migrations()`.
  - `begin_transaction(_per_migration=…)` opens a transaction only when `_per_migration == transaction_per_migration` (`A/alembic/runtime/migration.py#L406-L415`).
- **With `transaction_per_migration=True`:** one transaction per revision. The version-table update runs inside it (`migration.py#L603-L621`).
- **Opt-out for one statement:** `with op.get_context().autocommit_block(): …`.
  - It commits the current transaction ("the database transaction preceding the block is unconditionally committed"), switches the connection to `AUTOCOMMIT`, then starts a new transaction afterwards (`A/alembic/runtime/migration.py#L274-L360`).
  - Docs recommend `transaction_per_migration` together with autocommit blocks.
  - This is the supported way to run `CREATE INDEX CONCURRENTLY` / `ALTER TYPE … ADD VALUE`.
  - Without it, `CREATE INDEX CONCURRENTLY` fails inside the run's transaction.
- **Caveat:** `env.py` can do anything, such as an external transaction (`_in_external_transaction` makes `begin_transaction` a no-op, `migration.py#L406-L407`), custom `transactional_ddl`, or multiple databases. A rehearsal tool cannot assume the template.

### 5.4 History
- **Table:** `alembic_version (version_num VARCHAR(32) NOT NULL)`, primary key when `version_table_pk` (default) (`A/alembic/ddl/impl.py#L166-L172`; name option `version_table`, `migration.py#L183`).
- **It stores current heads only, not history.** Pending revisions are computed by walking the script DAG from the stored heads to the target.

### 5.5 Offline SQL: `--sql`
- **Command:** `alembic upgrade <target> --sql`, or `<start>:<end>`. "The start:end syntax is only allowed in offline mode" (`A/docs/build/offline.rst#L40-L56`).
- **Starting point:** without a start, output begins at base and includes `CREATE TABLE alembic_version` (`migration.py#L605-L609`).
- **BEGIN/COMMIT in output:** `BEGIN;` / `COMMIT;` are emitted according to the same `transaction_per_migration` rule (`migration.py#L446-L453`, `impl.emit_begin` / `emit_commit` at `A/alembic/ddl/impl.py#L691-L705`).
- **`autocommit_block` in offline mode:** emits `COMMIT` before the block and `BEGIN` after it (`migration.py#L320-L321,L355-L356`). The SQL script therefore reproduces the online semantics.
- **Limits:** scripts that read data (`SELECT` via `op.get_bind()`) "will not work in `--sql` mode" (`offline.rst`, "Writing Migration Scripts to Support Script Generation"). `env.py` offline mode needs `literal_binds=True` (template line 45).

---

## 6. MikroORM migrations (7.2.13)

### 6.1 On-disk layout
- **Files:** migration classes in `migrations.path` / `pathTs`, matched by glob `!(*.d).{js,ts,cjs}`.
- **File names:** `Migration<timestamp>[_<name>]` (`M/packages/core/src/utils/Configuration.ts#L115-L128`).
- **Order:** files are found with `fs.glob(pattern).sort()`, a plain lexical sort (`M/packages/core/src/utils/AbstractMigrator.ts#L557-L558`).
- **Snapshot:** a schema snapshot JSON lives in the migrations folder, used for diffing only, not for execution (`M/docs/docs/migrations.md#L108-L123`).
- **Down migrations:** the `down()` method in the same class. The default throws "This migration cannot be reverted" (`M/packages/migrations/src/Migration.ts#L29-L31`).
- **Migration names** are stored without extension (`migrations.md#L21`).

### 6.2 Statement splitting
- **No file parsing.** `up()` calls `this.addSql(sql)` to queue strings, query builders or `raw()` fragments. Each queued item is one `driver.execute` (`Migration.ts#L37-L39`; runner `M/packages/migrations/src/MigrationRunner.ts#L136-L155`).
- **Extra statements added by the runner:** before the queue it adds `set names '<charset>';`, plus `set session_replication_role = 'replica';` if `disableForeignKeys` (`M/packages/sql/src/dialects/postgresql/PostgreSqlSchemaHelper.ts#L122-L128,L1857-L1863`). It can also add a `set search_path` when `--schema` is used.
- **`this.execute(sql)`** in `up()` runs immediately, during `up()`, in the migration's transaction context (`Migration.ts#L54-L56`). It runs before the queued `addSql` statements.
- **No placeholders.**

### 6.3 Transaction semantics (PostgreSQL)
- **Defaults:** `transactional: true` (each migration in a transaction) and `allOrNothing: true` (all migrations of the run in one master transaction) (`Configuration.ts#L119-L120,L690-L710`). Docs: "By default, each migration will be executed inside a transaction, and all of them will be wrapped in one master transaction" (`migrations.md#L23`).
- **Code:**
  - `runMigrations` wraps the run in `connection.transactional(...)` when `transactional && allOrNothing` (`AbstractMigrator.ts#L729-L763`).
  - Each transactional migration runs `connection.transactional(..., { ctx: master })`, which creates a savepoint `trxN` (`MigrationRunner.ts#L44-L66`; savepoints in `M/packages/sql/src/AbstractSqlConnection.ts#L205-L224`).
  - The history insert uses the same transaction (`MigrationStorage.logMigration`, `ctx: tx ?? masterTransaction`, `M/packages/migrations/src/MigrationStorage.ts#L34-L39`).
- **Per-migration opt-out:** override `isTransactional(): boolean { return false; }` (`Migration.ts#L33-L35`). The runner then runs the queries with `driver.execute(sql)` and no transaction context (`MigrationRunner.ts#L29-L41`).
- **`CREATE INDEX CONCURRENTLY` with `allOrNothing: true`:** a non-transactional migration runs "on a different connection, outside of the master transaction, so it can't see tables created by earlier migrations in the same run, and it hangs on tables they altered…". The docs say to set `migrations.allOrNothing: false` too (`migrations.md#L44-L61`).
  - The history row for such a migration is still written in the master transaction (`afterRun()` is called without a transaction, so `logMigration` falls back to `masterTransaction`).
  - So the DDL commits independently while its history row can still be rolled back.
- **`transactional: false` globally:** no transactions at all (`AbstractMigrator.ts#L738-L740`).
- **Runtime schema** (`--schema`) is refused for non-transactional migrations (`MigrationRunner.ts#L30-L36`).

### 6.4 History
- **Table:** `mikro_orm_migrations` (`tableName`) with `id` (primary key), `name`, `executed_at` (`Configuration.ts#L116`; `MigrationStorage.ts#L94-L110,L150-L155`).
- **Pending:** files whose name, without `.js`/`.ts`, is not in the table (`AbstractMigrator.ts#L611`; `MigrationStorage.getMigrationName`).

### 6.5 Offline SQL
- **No supported offline mode was found for existing migrations.**
  - `migration:create --dump` (alias of an option in `M/packages/cli/src/commands/MigrationCommandFactory.ts#L110,L224-L232`) prints the SQL diff of a newly generated migration.
  - `migration:up` has `--from` / `--to` / `--only` but no dry-run (`migrations.md#L278-L296`).
- **Possible workaround (inference, unsupported):** instantiate the class, call `up()`, and read `getQueries()`, which is public (`Migration.ts#L71-L73`). This misses `this.execute()` calls and EntityManager work, which need a live connection, and conditional logic based on query results.

---

## 7. golang-migrate (v4.20.1), brief
1. **Layout:**
   - Files are `{version}_{title}.up.{ext}` and `{version}_{title}.down.{ext}`, matched by regex `^([0-9]+)_(.*)\.(down|up)\.(.*)$` (`GM/source/parse.go#L18-L22`).
   - Ordered by numeric version. Down files are separate.
   - No journal.
   - Lock: `pg_advisory_lock` (`GM/database/postgres/postgres.go`, Lock/Unlock).
2. **Splitting:**
   - Default: none. The whole file is one `ExecContext` (`postgres.go#L265-L281`).
   - Optional `x-multi-statement=true`: naive split on `;` (`postgres.go#L31,L196-L209`; `GM/database/multistmt/parse.go#L35-L38`), so `;` inside `$$` bodies breaks it.
   - No placeholders.
3. **Transactions:**
   - The tool opens none. A single-`Exec` multi-statement file becomes one implicit transaction through the simple protocol (`lib/pq`, see top).
   - Docs: "In PostgreSQL running multiple SQL statements in one `Exec` executes them inside a transaction… If you want to use `CREATE INDEX CONCURRENTLY` without activating multi-statement mode you have to put such statements in a separate migration files" (`GM/database/postgres/README.md`).
   - In multi-statement mode each statement autocommits.
   - Version bookkeeping happens outside the migration: `SetVersion(v, dirty=true)`, then `Run`, then `SetVersion(v, false)` (`GM/migrate.go#L738-L752`).
4. **History:**
   - Table: `schema_migrations(version bigint PRIMARY KEY, dirty boolean)`, one row holding the current version only (`postgres.go#L33,L355-L380,L481`).
   - Pending: versions greater than the current one. A dirty row blocks further runs.
5. **Offline SQL:** not applicable (SQL files).

## 8. dbmate (v2.38.2), brief
1. **Layout:**
   - Directory: `./db/migrations` by default (`DB/pkg/dbmate/db.go#L92`).
   - Files match `^(\d+).*\.sql$` (`db.go#L37-L38`) and are sorted by file name (`db.go#L607-L611`).
   - Up and down live in the same file, under `-- migrate:up [options]` and `-- migrate:down [options]`. Both blocks are required (`DB/pkg/dbmate/migration.go#L71-L72,L82-L86,L131-L140`).
   - A file may contain several `migrate:up` / `migrate:down` sections, each with its own options (`migration.go#L225-L260`).
2. **Splitting:** none inside a section. Each section's `Up` text is one `tx.Exec` (`db.go#L445-L447`). No placeholders.
3. **Transactions:**
   - One transaction per section by default. Option `transaction:false` on the directive line runs the section outside one (`migration.go#L60-L67`; `db.go#L461-L476`; README: "Migrations are run atomically inside a transaction", `DB/README.md#L51`).
   - Because `lib/pq` sends an argument-less `Exec` as a simple query, a `transaction:false` section that contains several statements still runs as one implicit transaction (inference from the PostgreSQL protocol plus `lib/pq`; not stated in dbmate docs). So `CREATE INDEX CONCURRENTLY` must be alone in its section.
   - The version row is inserted only after the last section, in that section's transaction or autocommit (`db.go#L440-L458`).
4. **History:** `schema_migrations(version varchar PRIMARY KEY)`, one row per applied file (`DB/pkg/driver/postgres/postgres.go#L359`). Pending means a file version with no row.
5. **Offline SQL:** not applicable.

---

## Summary: transaction mode on PostgreSQL (defaults)

| Tool | Default scope | Opt-out / variants | `CREATE INDEX CONCURRENTLY` | History written in the same transaction as the DDL? |
|---|---|---|---|---|
| Flyway 13.13 | One per migration (`group=false`) | `group=true` puts the whole run in one transaction. Per script: `.conf executeInTransaction=false`. Auto non-transactional when every statement is non-transactional. `mixed=true` makes a mixed script, or a mixed group, fully non-transactional. | Detected by regex; the script must contain only such statements, or use `mixed`. Docs also say to set `postgresql.transactional.lock=false`. | No. History goes over a separate "main" connection inside the advisory-lock transaction. |
| Prisma 7.10.1 (≥7.4.0) | **None**: each statement autocommits | None. Only explicit `BEGIN/COMMIT` in the file (undocumented). Falls back to one implicit transaction when `sqlparser` fails. | Works (PR #5767) | No (separate statements) |
| Prisma 7.0–7.3 | Whole file = one implicit transaction (simple query) | None | Fails if the file contains other statements | No |
| Prisma 8 RC | Whole run, one transaction (docs) | None documented | Not supported (docs) | Not verified |
| Drizzle 0.45 / kit 0.31 | **Whole run**, one transaction | None (neon-http: no transaction at all) | Always fails on transactional drivers | Yes |
| Drizzle v1 rc.6 | Whole run, one transaction ("or driver's equivalent") | Driver modes only | Fails | Yes |
| Django 6.1 | One per migration | `Migration.atomic = False`; per operation `atomic=True` inside it | Needs `atomic = False` (`AddIndexConcurrently` enforces it) | Yes when atomic; after the fact in autocommit when not |
| Alembic 1.20 (template `env.py`) | **Whole run**, one transaction | `transaction_per_migration=True`; `autocommit_block()` commits and runs in autocommit; `env.py` can override anything | Needs `autocommit_block()` | Yes (`alembic_version` update inside it) |
| MikroORM 7.2 | **Whole run** master transaction plus a savepoint per migration | `isTransactional()=false` per migration (needs `allOrNothing:false` too); `transactional:false` globally | Needs `isTransactional()=false` **and** `allOrNothing:false` (docs) | Yes, but for a non-transactional migration under `allOrNothing` the row is in the master transaction while the DDL is not |
| golang-migrate 4.20 | Whole file = one implicit transaction (single `Exec`) | `x-multi-statement=true` makes each statement autocommit | Put it in its own file, or use multi-statement | No (`dirty` flag before and after) |
| dbmate 2.38 | One per file section | `-- migrate:up transaction:false` | Alone in a `transaction:false` section | Yes for the last section |

## Open questions / where docs and code are silent or disagree

1. **Prisma 7 transaction semantics are undocumented.** Code (≥7.4.0) runs statements without a transaction. Before 7.4.0, and when `sqlparser` cannot parse a file, a file is one implicit transaction. A rehearsal tool must reproduce the `sqlparser` (Rust crate, `PostgreSqlDialect`) parse-or-fallback decision exactly, including which `sqlparser` version prisma-engines pins. Whether user-written `BEGIN;…COMMIT;` in `migration.sql` is officially supported is undocumented.
2. **Prisma 8 (`latest` on npm is an RC)** replaces `_prisma_migrations` with a "marker". Its table or schema location and its handling of `migration.sql`-era projects were not verified in source.
3. **Flyway's non-transactional regex list is incomplete for PostgreSQL.** `REINDEX TABLE|INDEX … CONCURRENTLY`, `ALTER TABLE … DETACH PARTITION … CONCURRENTLY`, `CREATE INDEX … CONCURRENTLY` written as `CREATE INDEX IF NOT EXISTS`… (the regex requires `INDEX CONCURRENTLY` adjacent) and `CREATE INDEX name CONCURRENTLY` (invalid anyway) are not matched (`PostgreSQLParser.java#L38-L40`). Flyway then runs them in a transaction and PostgreSQL errors. A rehearsal must copy Flyway's regexes, not PostgreSQL's real rule. How the "simplified statement" is normalised (case, whitespace, comments) before matching is decided in the base `Parser` and was not traced line by line.
4. **Flyway `postgresql.transactional.lock` and `CREATE INDEX CONCURRENTLY`:** docs say to set it to `false`, but not why. The likely mechanism is that the lock transaction stays open on the main connection while `CREATE INDEX CONCURRENTLY` waits for older transactions. That is my inference and should be verified empirically (does it hang or not on PG 16/17/18?).
5. **Flyway history versus DDL atomicity.** Code shows separate connections, so a crash between the migration commit and the history commit is possible. This is undocumented.
6. **Drizzle 0.x pending logic** compares journal `when` with `MAX(created_at)`, not hashes or names. Docs say nothing; a migration merged with an older `when` is silently skipped. v1 switches to name-based selection.
7. **Drizzle's `breakpoints:false` / journal `bps` flag** is read but unused by the PostgreSQL migrator. A file without breakpoints is sent as one `execute`. For `node-postgres` without params that is a multi-statement simple query; for `postgres-js` behaviour depends on `sql.unsafe`. Undocumented.
8. **MikroORM non-transactional migration under `allOrNothing: true`.** Docs describe the hang and visibility problem. Code also shows its history row is written in the master transaction (rolled back if a later migration fails) while the DDL is already committed. Undocumented, and should be verified empirically. Which pooled connection `driver.execute(sql)` with no context uses is not traced.
9. **MikroORM has no offline or dry-run SQL for existing migrations** (only `migration:create --dump`). Extracting `getQueries()` is a workaround I inferred; it is not an API contract.
10. **Django `sqlmigrate` needs a live database** (documented) and prints `RunPython` only as a comment. Output for non-atomic migrations omits per-operation `atomic=True` transaction wrappers.
11. **Alembic:** the transaction scope is defined by user `env.py`. The defaults above hold only for the generated template. Behaviour of multi-statement `op.execute()` strings on psycopg3 is undocumented.
12. **dbmate `transaction:false` with several statements in one section** still forms an implicit transaction via `lib/pq`'s simple protocol. Inferred from the PostgreSQL docs plus the `lib/pq` source; dbmate docs are silent.
13. **Prisma 7 directory sort** uses JavaScript `localeCompare` (locale-sensitive) rather than byte order. For non-ASCII or mixed-case directory names the order may differ from a naive sort.
