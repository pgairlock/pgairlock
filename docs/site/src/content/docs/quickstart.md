---
title: Quickstart
description: Start the lab, prepare a template, lint and rehearse a migration, and connect an agent.
sidebar:
  order: 1
---

## 1. Install

Download the archive for your platform from the releases page and check it against `checksums.txt`, or use the container image:

```sh
docker run --rm ghcr.io/pgairlock/pgairlock:<version> version
```

## 2. Start the lab

<!-- exit-codes -->
pgairlock only ever connects to a local lab Postgres (host `127.0.0.1` or `localhost`, the lab port, the maintenance database `postgres`). Anything else is refused with exit code 4.

```yaml
# lab/compose.yaml (in this repository; the root docker-compose.yml is the console demo)
services:
  lab:
    image: postgres:17
    command: ["postgres", "-c", "log_lock_waits=on", "-c", "deadlock_timeout=10ms"]
    environment:
      POSTGRES_PASSWORD: lab
    ports:
      - "127.0.0.1:55432:5432"
```

```sh
docker compose -f lab/compose.yaml up -d
export PGAIRLOCK_LAB_DSN='postgres://postgres:lab@127.0.0.1:55432/postgres?sslmode=disable'
```

## 3. Prepare a template

Rehearsals run on clones of a template database that holds your schema and representative fixture data (never production data). Create it, load it, then mark it as a template:

```sh
psql "$PGAIRLOCK_LAB_DSN" -c 'CREATE DATABASE pgairlock_golden'
psql "postgres://postgres:lab@127.0.0.1:55432/pgairlock_golden" -f schema-and-fixtures.sql
psql "$PGAIRLOCK_LAB_DSN" -c 'ALTER DATABASE pgairlock_golden IS_TEMPLATE true ALLOW_CONNECTIONS false'
export PGAIRLOCK_TEMPLATE=pgairlock_golden
```

If something fails after `pgairlock lab init`, run `pgairlock doctor`: it checks the lab read-only and prints a fix for each failed check. On a ready lab every check passes; `disk` is always skipped, and its fix shows how to look:

<!-- output-lab: pgairlock doctor -->
```text
lab_endpoint    pass  127.0.0.1:55432/postgres
lab_connect     pass  connected as postgres
server_version  pass  PostgreSQL 17 (server_version_num 170012)
lab_config      pass  /home/you/.config/pgairlock/lab.json
lab_roles       pass  pgairlock_rehearse, pgairlock_probe: least privilege, log in
template        pass  pgairlock_golden, 322.5 MiB
disk            skip  pgairlock cannot see the server's free disk space; each clone needs about 322.5 MiB free on the lab data volume

fixes:
  disk: docker compose -f lab/compose.yaml exec lab df -h /var/lib/postgresql/data
```

## 4. Lint, plan, rehearse

```sh
pgairlock lint migrations/V7__customer_idx.sql
pgairlock plan migrations/V7__customer_idx.sql
pgairlock rehearse --file migrations/V7__customer_idx.sql --out proof.json
pgairlock prove --proof proof.json --format md
```

Migrations kept in a tool's layout are read where they live and rehearsed the way that tool runs them (Flyway, Prisma Migrate and Drizzle Kit; see [Migration sources](/pgairlock/reference/sources/flyway/)): `pgairlock rehearse --from flyway --dir db/migration --tool-version 13.13.0 --out proof.json`. `lint` and `plan` take the same `--from`, `--dir`, `--pending` and `--tool-version` flags.

<!-- exit-codes -->
<!-- output: pgairlock lint --json docs/demo/V7__customer_idx.sql -->
Exit codes: `0` green, `1` red or lint findings, `2` usage, `3` amber, `4` refused by policy, `5` environment. Add `--json` to any command for the envelope `{ok, data, error, next_action, recovery, hints, diagnostics}`.

<!-- output: pgairlock lint docs/demo/V7__customer_idx.sql -->
A plain index build is flagged by lint (PGA001, PGA006) and, on a table large enough for the build to overlap the probes, rehearses red: writers wait for the whole build.

PGA011 flags adding a NOT NULL column without a default to an existing table, and setting NOT NULL on an existing column (including DDL derived by `pgairlock diff`). Add nullable, backfill in batches, add a CHECK (column IS NOT NULL) NOT VALID, validate it, then SET NOT NULL and drop the check. PostgreSQL 12+ can use the validated check to skip the SET NOT NULL scan; the short ACCESS EXCLUSIVE lock still needs a lock timeout. PGA011 is conservative: suppress the final SET with a reason documenting the validated check and server version.

```sql
CREATE INDEX customer_interactions_customer_idx ON customer_interactions (customer_id);
```

The concurrent build in a non-transactional file avoids the write stall:

```sql
-- pgairlock:no-transaction
CREATE INDEX CONCURRENTLY customer_interactions_customer_idx ON customer_interactions (customer_id);
```

## 5. In CI

See [GitHub Action](/pgairlock/github-action/) for a workflow that comments the proof on the pull request and uploads SARIF.

## 6. Connect a coding agent

The MCP server is propose-only. See [MCP](/pgairlock/mcp/) for Claude Code, Codex and Cursor configuration.
