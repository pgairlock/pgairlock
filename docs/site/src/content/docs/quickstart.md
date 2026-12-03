---
title: Quickstart
description: Start the lab, prepare a template, lint and rehearse a migration, and connect an agent.
sidebar:
  order: 1
---

## Install

Download the archive for your platform from the [releases page](https://github.com/pgairlock/pgairlock/releases) and check it against `checksums.txt` (the [README](https://github.com/pgairlock/pgairlock/blob/main/README.md#install) has the commands), use the container image `ghcr.io/pgairlock/pgairlock:<version>`, or build from source with Go 1.27+: `go build -o bin/pgairlock ./cmd/pgairlock`. The latest release is v0.2.0; `pgairlock doctor` and migration sources (`--from`) are on `main` and ship in v0.3.0.

## First proof

Run this from a clone of the repository with Docker and `pgairlock` on the `PATH`. It is the same lab as in the README's 60-second demo.

```sh
# 1. The lab: a local Postgres that only pgairlock talks to (127.0.0.1:55432 is the default lab port).
docker run -d --name pgairlock-lab -p 127.0.0.1:55432:5432 -e POSTGRES_PASSWORD=lab postgres:17 -c log_lock_waits=on -c deadlock_timeout=10ms
until docker exec pgairlock-lab pg_isready -h 127.0.0.1 -U postgres; do sleep 1; done

# 2. Demo template (2,000,000 rows) and the least-privilege lab roles (~/.config/pgairlock/lab.json).
pgairlock lab init

# 3. Check the lab: endpoint, connection, server version, lab config, roles and template.
pgairlock doctor

# 4. Lint and plan a plain CREATE INDEX, rehearse it and read the proof.
pgairlock lint docs/demo/V7__customer_idx.sql
pgairlock plan docs/demo/V7__customer_idx.sql
pgairlock rehearse --file docs/demo/V7__customer_idx.sql --out proof.json
pgairlock prove --proof proof.json --format md

# 5. The fixed migration: CREATE INDEX CONCURRENTLY in a no-transaction file.
pgairlock rehearse --file docs/demo/V8__customer_idx.sql --out green.json
pgairlock prove --proof green.json --format md
```

What each step does:

<!-- exit-codes -->
1. **The lab.** pgairlock only ever connects to a local lab Postgres: host `127.0.0.1` or `localhost`, the lab port, the maintenance database `postgres`. Anything else is refused with exit code 4. The lab may run PostgreSQL 14 to 18. If port 55432 is taken, publish another port and `export PGAIRLOCK_LAB_PORT=55433 PGAIRLOCK_LAB_DSN='postgres://postgres:lab@127.0.0.1:55433/postgres?sslmode=disable'`.
2. **`pgairlock lab init`** builds the demo template `pgairlock_golden` (2,000,000 rows in `customer_interactions`) and creates the roles migrations and probes run as; migrations never run as the admin. Their passwords go to a local `0600` config file. If the template already exists, lab init refuses; add `--force` to rebuild it.
3. **`pgairlock doctor`** checks the lab read-only and prints a fix for each failed check. Run it again whenever a later step fails with exit code 5.
   <!-- output: pgairlock lint docs/demo/V7__customer_idx.sql -->
4. **A plain index build** is flagged by lint (PGA001, PGA006). `plan` shows each statement's operation, lock and the invariants and attacks it requires. On a table large enough for the build to overlap the probes, the rehearsal is red: writers wait for the whole build.
5. **The concurrent build** in a file whose first line is `-- pgairlock:no-transaction` avoids the write stall, and ATK-003 checks that an interrupted build is repaired.

On a ready lab, `pgairlock doctor` prints (`disk` is always skipped; its fix shows how to look):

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
  disk: docker exec pgairlock-lab df -h /var/lib/postgresql/data
```

`pgairlock lint` prints each finding with its fix:

<!-- output: pgairlock lint docs/demo/V7__customer_idx.sql -->
```text
docs/demo/V7__customer_idx.sql:1: PGA001 error: CREATE INDEX on public.customer_interactions without CONCURRENTLY blocks writes for the whole build
  fix: use CREATE INDEX CONCURRENTLY in a file whose first line is -- pgairlock:no-transaction
docs/demo/V7__customer_idx.sql:1: PGA006 error: SHARE lock on public.customer_interactions without a lock_timeout in force
  fix: add SET lock_timeout = '100ms' (below the table's stall budget, 200 ms by default: queries queued behind the lock wait the whole lock_timeout; SET LOCAL inside a transaction) before the statement and retry on SQLSTATE 55P03
1 file(s), 2 finding(s)
```

<!-- exit-codes -->
<!-- output: pgairlock lint --json docs/demo/V7__customer_idx.sql -->
Exit codes: `0` green, `1` red or lint findings, `2` usage, `3` amber, `4` refused by policy, `5` environment. Add `--json` to any command for the envelope `{ok, data, error, next_action, recovery, hints, diagnostics}`. `docker rm -f -v pgairlock-lab` removes the lab.

PGA011 flags adding a NOT NULL column without a default to an existing table, and setting NOT NULL on an existing column (including DDL derived by `pgairlock diff`). Add nullable, backfill in batches, add a CHECK (column IS NOT NULL) NOT VALID, validate it, then SET NOT NULL and drop the check. PostgreSQL 12+ can use the validated check to skip the SET NOT NULL scan; the short ACCESS EXCLUSIVE lock still needs a lock timeout. PGA011 is conservative: suppress the final SET with a reason documenting the validated check and server version.

## Your own schema

Rehearsals run on clones of a template database that holds your schema and representative fixture data, never production data. Every table a migration touches needs a row with primary key `id = 0`: the read and write probes use it. Load the schema into a new database on the lab, vacuum it, seal it as a template and pass `--template`.

This example uses the template recipe of the [Railway gallery case](/pgairlock/gallery/railway-2025-10-28/) (a table `events` with its sentinel row; the recipe reads its row count from the setting `pgairlock.gallery_rows`). Replace the file with your own schema and fixtures:

```sh
docker exec pgairlock-lab psql -U postgres -c 'CREATE DATABASE myapp_tpl'
docker exec -i -e PGOPTIONS='-c pgairlock.gallery_rows=1000000' pgairlock-lab psql -U postgres -d myapp_tpl -v ON_ERROR_STOP=1 < lab/gallery/railway-2025-10-28/template.sql
docker exec pgairlock-lab psql -U postgres -d myapp_tpl -c 'VACUUM ANALYZE'
docker exec pgairlock-lab psql -U postgres -c 'ALTER DATABASE myapp_tpl IS_TEMPLATE true ALLOW_CONNECTIONS false'
pgairlock rehearse --template myapp_tpl --file lab/gallery/railway-2025-10-28/V1__incident.sql --out incident.json
```

`pgairlock lab init` must have run once on the lab (the roles). `PGAIRLOCK_TEMPLATE` sets the template for every command. Previous-version queries for ATK-001 go in a directory passed with `--queries`; an undo file passed with `--undo` enables ATK-004.

## Migration sources

Migrations kept in a tool's layout are read where they live and rehearsed the way that tool runs them (Flyway, Prisma Migrate and Drizzle Kit; see [Migration sources](/pgairlock/reference/sources/flyway/)): `pgairlock rehearse --from flyway --dir db/migration --tool-version 13.13.0 --out proof.json`. `lint` and `plan` take the same `--from`, `--dir`, `--pending` and `--tool-version` flags.

## In CI

See [GitHub Action](/pgairlock/github-action/) for a workflow that comments the proof on the pull request and uploads SARIF, and [GitLab CI](/pgairlock/gitlab-ci/) for the merge request component.

## Connect a coding agent

The MCP server is propose-only. See [MCP](/pgairlock/mcp/) for Claude Code, Codex and Cursor configuration.
