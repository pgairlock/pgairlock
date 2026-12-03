---
title: pgairlock and Database Lab Engine
description: What Postgres.ai's Database Lab Engine does, what pgairlock does differently, and when Database Lab Engine is the better choice.
sidebar:
  label: Database Lab Engine
  order: 5
---

Statements about Database Lab Engine (DBLab) link to its own documentation or source, checked 2026-12-03 (DBLab v4.2.2). Statements about pgairlock describe the `main` branch on that date.

Of the tools compared here, DBLab is the closest to pgairlock: both run a migration on a clone before it reaches production.

## What DBLab does

DBLab makes [thin, copy-on-write clones](https://github.com/postgres-ai/database-lab-engine#how-it-works) of a Postgres database. Teams use the clones for development, query optimization and [testing migrations in CI](https://postgres.ai/products/database-migration-testing).

For migrations there is the [DB Migration Checker](https://postgres.ai/docs/database-lab/db-migration-checker). A GitHub Action asks it to create a clone and run your migration commands there, with Flyway, Sqitch, Liquibase, Rails, Django or a custom Docker image. It watches for long-lasting locks, limits the total duration and collects artifacts such as `pg_stat_*` views. By default it observes every 10 seconds and allows locks of up to 10 seconds. In v4.2.2 the [lock query](https://github.com/postgres-ai/database-lab-engine/blob/v4.2.2/engine/internal/observer/queries.go) looks at `AccessExclusiveLock` on relations.

## What pgairlock does differently

| | DBLab with the DB Migration Checker | pgairlock |
|---|---|---|
| Data | [real or close-to-real data, same size](https://postgres.ai/docs/database-lab/db-migration-checker) | a lab template you build, never production data |
| Clone | thin clone | full copy (`CREATE DATABASE … TEMPLATE`), so clone time grows with the template |
| Migration | your tool's own commands | SQL files, or Flyway, Prisma Migrate and Drizzle Kit directories |
| Locks | duration of long-lasting locks | lock waits of read and write probes, sent every 10 ms, against a budget (200 ms by default) |
| Other checks | [total duration and success of the commands](https://github.com/postgres-ai/database-lab-engine/blob/v4.2.2/engine/internal/observer/observing_clone.go) | row counts and checksums, and [attacks](/pgairlock/reference/attacks/atk-001/) such as old application queries and rollback |
| Result | passed or failed, with artifacts | a Change Proof that a DBA who is not the author approves |

## When DBLab is the better choice

- You need to know how a migration behaves on data of production size and shape: how long it takes, or whether unexpected values make it fail. pgairlock tests only the data in your template.
- Your migrations run through Rails, Django, Sqitch or Liquibase. pgairlock reads none of those directly.
- You want clones for more than migrations, such as development branches or query tuning.
- You run PostgreSQL 10 to 13. DBLab [supports 10 to 18](https://github.com/postgres-ai/database-lab-engine#features), pgairlock 14 to 18.

The two answer different questions, and a team can use both: DBLab for behaviour on real data, pgairlock for lock waits, failure scenarios and approval. pgairlock connects only to its own local lab and is not built to run on a DBLab clone.
