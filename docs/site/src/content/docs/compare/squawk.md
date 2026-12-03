---
title: pgairlock and Squawk
description: What Squawk does, what pgairlock does differently, and when Squawk is the better choice.
sidebar:
  label: Squawk
  order: 1
---

Statements about Squawk link to its own documentation, checked 2026-12-03 (Squawk v2.74.0). Statements about pgairlock describe the `main` branch on that date.

## What Squawk does

Squawk is a [linter, code formatter and language server](https://github.com/sbdchd/squawk/blob/v2.74.0/README.md) for Postgres migrations and SQL. Its [rules](https://squawkhq.com/docs/rules) warn about statements that could block reads or writes or break existing clients. It reads SQL files, so it needs no database, and it can [comment on GitHub pull requests and run as a pre-commit hook](https://github.com/sbdchd/squawk/blob/v2.74.0/README.md#bot-setup).

Its documentation is clear about the boundary: a migration that passes the lint [is not automatically safe to run](https://squawkhq.com/docs/safe_migrations), and it recommends a short `lock_timeout` with retries.

## What pgairlock does differently

- pgairlock also has a linter, with a [smaller set of rules](/pgairlock/reference/rules/pga001/), but lint findings never decide a verdict.
- It runs the migration on a clone of a lab template and measures how long read and write probes wait for locks, against a budget.
- It [attacks](/pgairlock/reference/attacks/atk-001/) the migration, for example with the previous application version's queries or with a long reader in front of an `ALTER TABLE`.
- The result is a Change Proof that a DBA who is not the author approves.

## When Squawk is the better choice

- You want feedback in the editor or on every commit, without Docker or a lab database.
- You want broader static coverage. Squawk has more rules than pgairlock, including rules for column types and for dropping objects.
- You also want SQL formatting.

The two work together: Squawk on every commit, pgairlock on the migrations that need evidence before approval.
