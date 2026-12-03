# Case study: three e-commerce migrations

The source is an open-source e-commerce platform (MIT-licensed, TypeScript, MikroORM migrations). Its schema changes are TypeScript classes that pass SQL strings to the migration runner. Each migration runs in one transaction unless the class opts out.

This page runs pgairlock on three migrations adapted from real migrations of that project, and on corrected versions of them. The SQL files in [`ecommerce-migrations/`](ecommerce-migrations/) are not copied: they are rewritten with the same structure, the same statement types in the same order, and the same PostgreSQL locking behaviour. The table names are generic.

All numbers below are copied from the proofs in [`ecommerce-migrations/proofs/`](ecommerce-migrations/proofs/). They were measured on clones of a synthetic lab template, with pgairlock's probe workload. They are not production measurements; see [What this does not show](#what-this-does-not-show).

## Summary

| File | What it is | Verdict | Perf trial: read / write stall (budget 200 ms) | Attack that broke |
|---|---|---|---|---|
| `V1__scheduler_original.sql` | job-runs migration, as structured upstream | red | 338.651 / 338.648 ms | ATK-005a (5327 ms), ATK-005b (286 ms) |
| `V2__scheduler_fixed.sql` | CONCURRENTLY IF NOT EXISTS, `lock_timeout = '2s'` | red | 3.332 / 3.361 ms | ATK-005a (2000 ms), ATK-003 (re-run leaves the index invalid) |
| `V7__scheduler_fixed_short_timeout.sql` | same, `lock_timeout = '100ms'` | red | 3.862 / 3.869 ms | ATK-003 (re-run leaves the index invalid) |
| `V10__scheduler_fixed_rerunnable.sql` | V7 plus `DROP INDEX CONCURRENTLY IF EXISTS` before the build | **green** | 3.315 / 3.327 ms | none |
| `V3__sales_lines_original.sql` | order-lines migration, as structured upstream | red | 15,284.413 / 15,284.571 ms | ATK-005a (20126 ms), ATK-005b (15063 ms) |
| `V4__sales_lines_fixed.sql` | batched backfill, CONCURRENTLY, `lock_timeout = '2s'` | red | 4.456 / **613.692** ms | ATK-005a (1998 ms) |
| `V8__sales_lines_fixed_short_timeout.sql` | same, `lock_timeout = '100ms'` | **amber** | 28 / 72.322 ms | none; the `DO` backfill block is not modeled |
| `V5__catalog_original.sql` | product-catalog migration, as structured upstream | red | 848.804 / 848.809 ms | ATK-001 (`42703`), ATK-005a (6122 ms) |
| `V6__catalog_fixed.sql` | NOT VALID FK, unique indexes CONCURRENTLY, `lock_timeout = '2s'`, renames kept | red | 27.464 / 30.745 ms | ATK-001 (`42703`), ATK-005a (1999 ms) |
| `V9__catalog_fixed_short_timeout.sql` | same, `lock_timeout = '100ms'` | red | 12.278 / 12.961 ms | ATK-001 (`42703`) |

The "perf trial" stall is the longest a read or write probe on the table waited while the migration ran with no other load. The attack numbers are the stalls the attacks measured.

## The template

pgairlock rehearses on clones of a lab template, so the template needs the tables these migrations touch. [`ecommerce-migrations/build-template.sql`](ecommerce-migrations/build-template.sql) creates `ecom_lab_template` with three tables shaped like the upstream ones just before each studied migration: same column counts and types, same defaults and the same existing indexes. It fills them with deterministic synthetic rows:

| Table | Rows |
|---|---|
| `scheduled_job_runs` | 3,000,001 |
| `sales_order_lines` | 2,000,001 |
| `catalog_products` | 1,000,001 |

Two deliberate differences from upstream:
- `id` is `bigint`, not `uuid`. pgairlock v0.1 probes run `SELECT 1 FROM t WHERE id = $1` and `UPDATE t SET id = id WHERE id = 0` against a sentinel row with id 0, so they need an integer `id`. Row 0 of each table is that sentinel row.
- Foreign keys to tables outside the template are left out; their columns are kept.

The template is 1665 MB on the lab (PostgreSQL 17.12, Docker on an Apple M4). pgairlock accepts any lab database marked `datistemplate` through `--template` or `PGAIRLOCK_TEMPLATE`. It needs no extra grants: for each clone, pgairlock makes the least-privilege rehearse role the owner of the database and its relations and grants the probe role `SELECT (id), UPDATE (id)` on the touched tables, as it does for the default template. The roles come from `pgairlock lab init`.

## 1. Job runs: five columns and a plain index in one transaction

[`V1__scheduler_original.sql`](ecommerce-migrations/V1__scheduler_original.sql):

```sql
ALTER TABLE scheduled_job_runs ADD COLUMN IF NOT EXISTS payload jsonb;
-- … four more nullable columns: queue_job_id, queue_name, error_stack, duration_ms
CREATE INDEX IF NOT EXISTS scheduled_job_runs_queue_idx ON scheduled_job_runs (queue_job_id, queue_name);
```

Each `ADD COLUMN` of a nullable column only changes the catalog, but it takes an ACCESS EXCLUSIVE lock. In one transaction that lock is held until commit, which comes after the index build, so reads and writes both wait for the whole migration.

`pgairlock lint` ([`lint.txt`](ecommerce-migrations/lint.txt)) reports seven errors: PGA006 (no `lock_timeout`) on each `ALTER` and on the index, and PGA001 (`CREATE INDEX` without `CONCURRENTLY`).

Rehearsal of V1 ([`V1.md`](ecommerce-migrations/proofs/V1.md)): **red**. Migration 347.39 ms; read stall 338.651 ms and write stall 338.648 ms against a 200 ms budget. ATK-005b measured a 286 ms write stall during a 285 ms index build. ATK-005a (a reader holds a transaction open for 5000 ms before the migration starts) measured a 5327 ms read stall. The `ALTER` queues behind the reader, every later read queues behind the `ALTER`, and the DDL committed only after the reader finished.

The first correction, [`V2__scheduler_fixed.sql`](ecommerce-migrations/V2__scheduler_fixed.sql), is a `-- pgairlock:no-transaction` file with `SET lock_timeout = '2s'` and `CREATE INDEX CONCURRENTLY IF NOT EXISTS`. This is the change PGA001 and PGA006 suggest, with the `'2s'` value their fix text names. Result ([`V2.md`](ecommerce-migrations/proofs/V2.md)): **red**.
- The performance trial held: read 3.332 ms, write 3.361 ms.
- ATK-005a broke: read stall 2000 ms, DDL failed with `55P03`. With a reader holding the table, the `ALTER` waited the full 2 s before giving up, and reads queued behind it for that time.
- ATK-003 broke. The concurrent build was cancelled in "building index: scanning table" and left an invalid index. Re-running the file, as an interrupted deploy would, kept it invalid: `IF NOT EXISTS` sees the invalid index as existing and skips the build. The documented repair (`DROP INDEX CONCURRENTLY`, then retry) would fix it, but the file does not do it.

The second correction, [`V7__scheduler_fixed_short_timeout.sql`](ecommerce-migrations/V7__scheduler_fixed_short_timeout.sql), only changes the timeout to `'100ms'`, below the budget. Result ([`V7.md`](ecommerce-migrations/proofs/V7.md)): **red**. Read stall 3.862 ms, write stall 3.869 ms; ATK-005a held with a read stall of 101 ms, DDL failed with `55P03`. ATK-003 broke for the same reason as in V2: a re-run after an interrupted build leaves the index invalid.

The third correction, [`V10__scheduler_fixed_rerunnable.sql`](ecommerce-migrations/V10__scheduler_fixed_rerunnable.sql), adds `DROP INDEX CONCURRENTLY IF EXISTS` right before the build, so a re-run replaces an invalid index instead of skipping it. Result ([`V10.md`](ecommerce-migrations/proofs/V10.md)): **green**. Read stall 3.315 ms, write stall 3.327 ms; ATK-003 held (the re-run left 0 invalid indexes); ATK-005a held with a read stall of 101 ms, DDL failed with `55P03`. A deploy with this file must retry on `55P03`, and can re-run the file after an interruption.

## 2. Order lines: a full-table backfill and a plain index in one transaction

Upstream, the migration repeats the same three steps for four line tables. This study takes one of them, [`V3__sales_lines_original.sql`](ecommerce-migrations/V3__sales_lines_original.sql):

```sql
ALTER TABLE sales_order_lines
  ADD COLUMN base_quantity numeric(18,6) NOT NULL DEFAULT 0,
  ADD COLUMN base_unit text,
  ADD COLUMN unit_conversion jsonb;
UPDATE sales_order_lines
   SET base_quantity = coalesce(quantity, 0), base_unit = quantity_unit
 WHERE unit_conversion IS NULL;
CREATE INDEX sales_order_lines_base_qty_idx ON sales_order_lines (organization_id, tenant_id, base_unit, base_quantity);
```

On PostgreSQL 11 and later, the `NOT NULL DEFAULT 0` column is a catalog-only change. The `UPDATE` rewrites every row, because the condition column was just added and is null everywhere. The whole transaction keeps the ACCESS EXCLUSIVE lock of the `ALTER`.

`pgairlock lint` reports PGA006 on the `ALTER` and on the index, and PGA001 on the index. It has no rule for the `UPDATE`, and the plan lists it as not modeled.

Rehearsal of V3 ([`V3.md`](ecommerce-migrations/proofs/V3.md)): **red**. Migration 15,293.261 ms; read stall 15,284.413 ms, write stall 15,284.571 ms. ATK-005b measured a 15063 ms write stall (index build 2671 ms). ATK-005a measured a 20126 ms read stall. The rehearsal measured the stall caused by the `UPDATE`, although no lint rule or plan entry covers it.

The correction runs outside a transaction:
1. the `ALTER`, with a `lock_timeout`;
2. the backfill, in a `DO` block that updates 5000 rows per batch by keyset on `id` and commits after each batch;
3. `CREATE INDEX CONCURRENTLY`.

Two versions were rehearsed:
- [`V4__sales_lines_fixed.sql`](ecommerce-migrations/V4__sales_lines_fixed.sql) (`'2s'`, [`V4.md`](ecommerce-migrations/proofs/V4.md)): **red**. Migration 23,975.291 ms. Read stall 4.456 ms; the write stall was 613.692 ms, over the budget. ATK-003 held. ATK-005a broke with 1998 ms, DDL failed with `55P03`.
- [`V8__sales_lines_fixed_short_timeout.sql`](ecommerce-migrations/V8__sales_lines_fixed_short_timeout.sql) (`'100ms'`, [`V8.md`](ecommerce-migrations/proofs/V8.md)): **amber**. Migration 31,386.165 ms. Read stall 28 ms, write stall 72.322 ms. ATK-003 held; ATK-005a held with 97 ms, DDL failed with `55P03`. The verdict is amber, not green, because statement 3, the `DO` block, is not modeled by the plan, so pgairlock cannot state which locks it takes. The measured stalls are within budget, but a reviewer has to read that block.

V4 and V8 run the same backfill. Their write stalls come from the batch that contains the sentinel row: the write probe waits for that batch's row locks until its `COMMIT`. That wait was 613.692 ms in the V4 run and 72.322 ms in the V8 run. The lab is shared with other jobs, and the two migrations took 24 s and 31 s, so batch time varies with load. A smaller batch shortens the wait.

## 3. Product catalog: renames, a foreign key and two unique constraints

[`V5__catalog_original.sql`](ecommerce-migrations/V5__catalog_original.sql) creates a new table, `catalog_option_sets`, with an index and a unique constraint, then changes `catalog_products`:

```sql
ALTER TABLE catalog_products DROP CONSTRAINT catalog_products_scope_code_key;
ALTER TABLE catalog_products ADD COLUMN sku text, ADD COLUMN slug text, ADD COLUMN option_set_id uuid;
ALTER TABLE catalog_products ADD CONSTRAINT catalog_products_option_set_fk
  FOREIGN KEY (option_set_id) REFERENCES catalog_option_sets (id) ON UPDATE CASCADE ON DELETE SET NULL;
ALTER TABLE catalog_products RENAME COLUMN name TO title;
ALTER TABLE catalog_products RENAME COLUMN code TO subtitle;
ALTER TABLE catalog_products ADD CONSTRAINT catalog_products_scope_slug_key UNIQUE (organization_id, tenant_id, slug);
ALTER TABLE catalog_products ADD CONSTRAINT catalog_products_scope_sku_key UNIQUE (organization_id, tenant_id, sku);
```

What each part locks or breaks:
- `ADD CONSTRAINT … UNIQUE` builds a unique index under an ACCESS EXCLUSIVE lock.
- The foreign key validates every row under a SHARE ROW EXCLUSIVE lock.
- The renames break any running application version that still reads `name` or `code`.

For ATK-001, the rehearsals used three previous-version queries written for this study: [`ecommerce-migrations/queries/`](ecommerce-migrations/queries/). `q003` reads `id, name, code, product_type, is_active` from `catalog_products`.

What `pgairlock lint` reported when this study was recorded ([`lint.txt`](ecommerce-migrations/lint.txt)):
- PGA009 on both renames.
- PGA006 on the `DROP CONSTRAINT`, the `ADD COLUMN` and both renames.
- PGA001 and PGA006 on the index of the newly created table.
- Nothing on the foreign key or on the two `ADD CONSTRAINT … UNIQUE` statements. The plan listed the unique constraints as not modeled.

Current versions report PGA012 on the foreign key and PGA001 on both unique constraints of `catalog_products`, PGA006 on all three, and nothing on the index of the new table.

Rehearsal of V5 ([`V5.md`](ecommerce-migrations/proofs/V5.md)): **red**. Migration 860.595 ms; read stall 848.804 ms, write stall 848.809 ms. ATK-001 broke with `q003: 42703 column "name" does not exist`. ATK-005a broke with a 6122 ms read stall.

The correction makes two changes:
- The foreign key is added `NOT VALID` and validated in a separate statement.
- Each unique constraint is built as `CREATE UNIQUE INDEX CONCURRENTLY` followed by `ADD CONSTRAINT … UNIQUE USING INDEX`.

It keeps the renames as written. No change to locking makes a rename safe for the previous application version; that needs an expand/contract change in the application.

- [`V6__catalog_fixed.sql`](ecommerce-migrations/V6__catalog_fixed.sql) (`'2s'`, [`V6.md`](ecommerce-migrations/proofs/V6.md)): **red**. Read stall 27.464 ms, write stall 30.745 ms. ATK-003 held. ATK-001 broke (`42703`), and ATK-005a broke with 1999 ms.
- [`V9__catalog_fixed_short_timeout.sql`](ecommerce-migrations/V9__catalog_fixed_short_timeout.sql) (`'100ms'`, [`V9.md`](ecommerce-migrations/proofs/V9.md)): **red**. Read stall 12.278 ms, write stall 12.961 ms. ATK-003 held, and ATK-005a held with 101 ms. ATK-001 still broke with `q003: 42703 column "name" does not exist`.

The locking fixes brought the stalls under budget. The verdict stays red because of the renames.

## What the runs showed about pgairlock

- The rehearsal measured stalls from statements that the lint rules and the plan do not model: the `UPDATE` backfill in V3 and the `ADD CONSTRAINT … UNIQUE` statements in V5. Those statements appear under "Not checked" in the proofs.
- The fix text of PGA006 suggests `SET lock_timeout = '2s'`. Against the default 200 ms budget, ATK-005a broke all three files that used `'2s'`. All three passed ATK-005a with `'100ms'`.
- PGA001 also fires on `CREATE INDEX` on a table created earlier in the same file (`catalog_option_sets`). That table is empty and no other session can be using it.
- When a migration creates a table, the proof carries two errored observations for it, `row_count_before` and `table_checksum_before` (SQLSTATE `42P01`), because the table does not exist before the migration. They did not decide the verdict.
- `--cr` must match `CR-<n>`. A proof written with another id fails schema validation when `prove --proof` renders it.
- `CREATE INDEX CONCURRENTLY IF NOT EXISTS` alone is not safe to re-run: after an interrupted build it skips the invalid index. ATK-003 re-runs the file and breaks on V2 and V7; V10 drops the index concurrently first, as later concurrent migrations in the same upstream project do.

## What this does not show

- **Not production.** All runs are on clones of a lab template on one local PostgreSQL 17.12 server that other jobs also use. Production hardware, configuration, replication, autovacuum and concurrent load are different.
- **Adapted SQL and synthetic data.** The migrations are rewritten, not the upstream files. The rows are generated, and `id` is `bigint` instead of `uuid`. Table sizes (1 to 3 million rows) were chosen to make stalls measurable. Build and backfill times scale with real sizes and value distributions.
- **Probe workload only.** The measured workload is pgairlock's read and write probes on the sentinel row: one of each per table, every 10 ms. It is not the application's traffic. A real request that touches other rows, or many rows, can wait longer or shorter.
- **Partial migrations.** The order-lines study uses one of the four tables its upstream migration changes. The template leaves out foreign keys to tables it does not contain.
- **No rollback test.** No down migrations were supplied. ATK-004 was required only for the catalog files, and it is inconclusive there.
- **Hand-written old-app queries.** ATK-001 used three queries written for this study, not the application's real query set.
- **One run each.** Each file was rehearsed once, and the numbers vary between runs (see the V4 and V8 write stalls).

## Reproduce

Requirements: Go, Docker, and the local lab from [`lab/`](../../lab/) on `127.0.0.1:55432`, with the lab roles from `pgairlock lab init`.

```sh
go build -o pgairlock ./cmd/pgairlock
export PGAIRLOCK_LAB_DSN='postgres://postgres:lab@127.0.0.1:55432/postgres?sslmode=disable'

# Template (1.7 GB). Re-running replaces it.
docker exec -i pgairlock-lab psql -U postgres -d postgres -v ON_ERROR_STOP=1 \
  < docs/case-studies/ecommerce-migrations/build-template.sql

cd docs/case-studies/ecommerce-migrations
../../../pgairlock lint V*.sql
for n in 1 2 3 4 5 6 7 8 9 10; do
  f=$(ls V${n}__*.sql)
  ../../../pgairlock rehearse --file "$f" --template ecom_lab_template --queries queries \
    --cr CR-$n --out proofs/V$n.json
  ../../../pgairlock prove --proof proofs/V$n.json --format md > proofs/V$n.md
done

# Remove the template afterwards.
docker exec pgairlock-lab psql -U postgres -c "ALTER DATABASE ecom_lab_template IS_TEMPLATE false" \
  -c "DROP DATABASE ecom_lab_template"
```

The proofs in this directory were produced with pgairlock at commit `d7aeb6c`, on 2026-11-29, except V2, V7 and V10, which were rehearsed again at commit `0535b7a` on 2026-12-01 after ATK-003 started re-running `IF NOT EXISTS` files. [`lint.txt`](ecommerce-migrations/lint.txt) is from `d7aeb6c` and covers V1 to V9; V10 has no lint findings.
