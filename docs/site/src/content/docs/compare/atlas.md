---
title: pgairlock and Atlas
description: What Atlas does, what pgairlock does differently, and when Atlas is the better choice.
sidebar:
  label: Atlas
  order: 3
---

Statements about Atlas link to its own documentation, checked 2026-12-03 (Atlas v1.4). Statements about pgairlock describe the `main` branch on that date.

## What Atlas does

Atlas [manages and migrates database schemas](https://github.com/ariga/atlas#readme). It compares a desired schema, written in HCL, SQL or an ORM, with the current one, plans the migration and applies it. It supports PostgreSQL and many other databases.

It also has features that check a change before it ships:

- **Linting.** [Analyzers](https://atlasgo.io/lint/analyzers) report destructive changes, table locks, rewrites and more. `atlas migrate lint` [needs Atlas Pro](https://atlasgo.io/versioned/lint) since v0.38.
- **Tests.** [`atlas migrate test`](https://atlasgo.io/testing/migrate) runs migrations on a dev database with test data and checks the result (Atlas Pro).
- **Profiling.** The [profiler](https://atlasgo.io/testing/profile) reports the locks each statement takes and for how long, and a test can fail when a lock blocks reads or writes for too long. It is in preview for a subset of Teams and Enterprise customers.
- **Approval.** A [declarative plan](https://atlasgo.io/declarative/plan) can be reviewed and approved in advance. The approved statements run only on a database in the state they were planned for (Atlas Pro).

The [Community Edition](https://atlasgo.io/community-edition) is Apache-2.0 and does not include these four features. The standard distribution is under the Atlas MSA.

## What pgairlock does differently

- pgairlock does not plan or apply migrations. It takes the SQL you already have and produces evidence about it.
- It measures what other sessions experience: read and write probes run during the migration, and the budget applies to their lock waits.
- It runs [attacks](/pgairlock/reference/attacks/atk-001/) selected from the plan, such as an interrupted concurrent index build or a rollback with the undo file. You do not write a test for each migration.
- Approval covers the proof, and neither the author nor an agent token can give it.
- All of it is Apache-2.0.

## When Atlas is the better choice

- You want one tool to define the schema, generate migrations and deploy them.
- You use databases other than PostgreSQL.
- You want to assert what a data migration does to specific rows. Atlas tests are written for that.
- You want [drift detection](https://atlasgo.io/community-edition) or deployment through [Kubernetes or Terraform](https://github.com/ariga/atlas#integrations).

The two can be combined: Atlas writes a plain SQL migration file and pgairlock rehearses that file. pgairlock does not read an Atlas migrations directory.
