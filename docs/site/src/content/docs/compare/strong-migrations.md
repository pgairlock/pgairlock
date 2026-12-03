---
title: pgairlock and strong_migrations
description: What strong_migrations does, what pgairlock does differently, and when strong_migrations is the better choice.
sidebar:
  label: strong_migrations
  order: 2
---

Statements about strong_migrations link to its own documentation, checked 2026-12-03. Statements about pgairlock describe the `main` branch on that date.

## What strong_migrations does

strong_migrations is a Ruby gem for Active Record migrations. It [detects potentially dangerous operations, prevents them from running by default and explains a safer way](https://github.com/ankane/strong_migrations#how-it-works). It supports [PostgreSQL, MySQL and MariaDB](https://github.com/ankane/strong_migrations#strong-migrations).

It can also change how a migration runs: [`safe_by_default`](https://github.com/ankane/strong_migrations#safe-by-default) performs some operations the safe way, such as adding an index or a foreign key. It can set [lock and statement timeouts](https://github.com/ankane/strong_migrations#migration-timeouts) and has an experimental option to [retry after a lock timeout](https://github.com/ankane/strong_migrations#lock-timeout-retries).

Raw SQL in `execute` [cannot be inspected](https://github.com/ankane/strong_migrations#assuring-safety), so it is stopped until the author marks it with `safety_assured`.

## What pgairlock does differently

- pgairlock reads SQL, not Ruby: single files, or a Flyway, Prisma Migrate or Drizzle Kit directory. It has no Active Record source, so a Rails team has to give it the SQL of the migration.
- It runs that SQL exactly as written on a clone of a lab template and measures lock waits. It never rewrites a statement or adds a timeout.
- It checks the previous application version's queries by [running them](/pgairlock/reference/attacks/atk-001/) after the migration.
- It produces a proof for a DBA to approve and does not apply migrations.

## When strong_migrations is the better choice

- Your migrations are Active Record migrations. The check happens where the migration runs, with no lab and no extra step.
- You want unsafe operations stopped or replaced automatically, not reported.
- You use MySQL or MariaDB. pgairlock supports only PostgreSQL.

Both can be useful in a Rails project: the gem for every migration, and pgairlock for the SQL that ends up inside `safety_assured`.
