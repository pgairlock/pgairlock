---
title: pgairlock and pgroll
description: What pgroll does, what pgairlock does differently, and when pgroll is the better choice.
sidebar:
  label: pgroll
  order: 4
---

Statements about pgroll link to its own documentation, checked 2026-12-03 (pgroll v0.16.3). Statements about pgairlock describe the `main` branch on that date.

## What pgroll does

pgroll [applies schema migrations to Postgres while the old and the new schema version both work](https://github.com/xataio/pgroll#readme). It follows an [expand/contract pattern](https://github.com/xataio/pgroll/blob/main/docs/concepts.md): the start phase makes only additive changes, backfills columns where needed and keeps old and new columns in sync with triggers. The complete phase removes the old version. Until then, the migration [can be rolled back](https://github.com/xataio/pgroll#rolling-back-a-migration).

Migrations are [declarative](https://github.com/xataio/pgroll/blob/main/docs/why-use-pgroll.md), so pgroll chooses the steps and keeps locks short. Its DDL runs with a [`lock_timeout`](https://github.com/xataio/pgroll/blob/main/docs/cli/README.md), 500 ms by default. Applications choose a schema version [through `search_path`](https://github.com/xataio/pgroll/blob/main/docs/guides/clientapps.mdx).

There is a raw SQL operation for what pgroll does not model. pgroll [cannot guarantee](https://github.com/xataio/pgroll/blob/main/docs/operations/raw_sql.mdx) that those migrations are safe.

## What pgairlock does differently

The tools solve different steps. pgroll changes how a migration runs in production. pgairlock produces evidence about a migration before anyone approves it, and never connects to production.

- pgairlock rehearses plain SQL exactly as written. It does not read pgroll migration files.
- It does not make a breaking change safe. It [shows that the change breaks](/pgairlock/reference/attacks/atk-001/) the previous application version's queries, and the author has to fix it.

## When pgroll is the better choice

- You need a breaking change, such as a rename or a type change, while old and new application versions run side by side.
- You want backfills and the sync between old and new columns done for you.
- You want to roll back during the rollout without writing an undo file.
- Your applications can set `search_path` when they connect.

If you use pgroll, pgairlock can still rehearse the SQL you would put in a raw SQL operation.
