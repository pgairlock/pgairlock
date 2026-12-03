---
title: GitHub Action
description: Comment the Change Proof on pull requests and upload SARIF.
sidebar:
  order: 1
---

The action lints the changed migration, rehearses it against a Postgres service, then publishes before it decides: artifacts (`proof.json`, `proof.md`, `pgairlock.sarif`) → SARIF → one pull request comment (updated in place) → **then** it fails according to `fail-on`.

```yaml
name: pgairlock
on:
  pull_request:            # never pull_request_target: the job runs pull request code
    paths: ["migrations/**"]

permissions:
  contents: read
  pull-requests: write     # the proof comment
  security-events: write   # SARIF upload

jobs:
  proof:
    runs-on: ubuntu-latest
    services:
      postgres:
        image: postgres:17
        env:
          POSTGRES_PASSWORD: lab
        ports: ["5432:5432"]
        options: >-
          --health-cmd "pg_isready -U postgres" --health-interval 5s --health-timeout 5s --health-retries 10
    env:
      PGAIRLOCK_LAB_DSN: postgres://postgres:lab@localhost:5432/postgres?sslmode=disable
      PGAIRLOCK_LAB_PORT: "5432"
      PGAIRLOCK_TEMPLATE: myapp_tpl
    steps:
      - uses: actions/checkout@<sha>   # pin by SHA
        with:
          fetch-depth: 0
      - name: Install pgairlock   # release binary, verified against checksums.txt
        env:
          GH_TOKEN: ${{ github.token }}
        run: |
          mkdir -p "$RUNNER_TEMP/bin" && cd "$RUNNER_TEMP/bin"
          gh release download v0.3.0 -R pgairlock/pgairlock -p pgairlock_0.3.0_linux_amd64.tar.gz -p checksums.txt
          sha256sum --check --ignore-missing checksums.txt
          tar -xzf pgairlock_0.3.0_linux_amd64.tar.gz pgairlock
      - name: Lab roles on the service
        run: '"$RUNNER_TEMP/bin/pgairlock" lab init --rows 100000'
      - name: Your template
        run: |
          psql "$PGAIRLOCK_LAB_DSN" -c 'CREATE DATABASE myapp_tpl'
          psql "postgres://postgres:lab@localhost:5432/myapp_tpl" -f lab/template.sql   # schema + fixture data + sentinel rows (id = 0)
          psql "$PGAIRLOCK_LAB_DSN" -c 'ALTER DATABASE myapp_tpl IS_TEMPLATE true ALLOW_CONNECTIONS false'
      - name: Changed migrations
        id: changed
        run: echo "files=$(git diff --name-only --diff-filter=AM "origin/${GITHUB_BASE_REF}...HEAD" -- 'migrations/*.sql' | tr '\n' ' ')" >> "$GITHUB_OUTPUT"
      - uses: pgairlock/pgairlock/action@<sha>   # pin by SHA
        with:
          binary-path: ${{ runner.temp }}/bin/pgairlock
          files: ${{ steps.changed.outputs.files }}
          pg-version: "17"
          fail-on: red             # red | amber | never
```

## Inputs

| Input | Default | Meaning |
|---|---|---|
| `binary-path` | — | Executable built earlier in the job; takes precedence over `version`. |
| `version` | — | Release tag (for example `v0.3.0`) to download for the runner (Linux or macOS, amd64 or arm64); the archive is verified against `checksums.txt`. |
| `files` | — | Changed migration files (no glob expansion). |
| `pattern` | `migrations/**/*.sql` | Bash globstar pattern when `files` is empty. |
| `from` | — | Migration tool: `flyway`, `prisma` or `drizzle`. With `dir`, rehearse the tool's pending migrations as the tool runs them (see below). Exclusive with `files`. |
| `dir` | — | The tool's migrations directory, relative to the repository root. |
| `tool-version` | — | With `from`: the version of the tool that runs the migrations (for example `13.13.0`; for Drizzle the `drizzle-orm` version). |
| `pending` | `all` | With `from`: `all` or `after:<id>` (passed as `--pending`). |
| `prisma-parse` | — | With `from: prisma`: `split` or `whole`, a declared fact about Prisma's parser (the proof is at best amber). |
| `base-sha` | pull request base | With `from`/`dir`: the commit changed-migration detection compares with. Empty: always run. |
| `pg-version` | `17` | Expected Postgres major version of the lab. |
| `fail-on` | `red` | `red`, `amber` or `never` (usage, policy and environment errors always fail). |
| `comment` | `true` | One comment marked `<!-- pgairlock-proof -->`, updated in place. |
| `sarif` | `true` | Upload SARIF to code scanning. |
| `artifact-name` | `pgairlock-proof` | Unique per run when the action runs more than once in a job. |

Outputs: `exit-code`, `verdict`, `out-dir`, `skipped`.

Set `binary-path` or `version`; with neither, the action fails. `pgairlock lab init` creates the least-privilege lab roles and must run before the action, so the example installs the release binary in a step and passes `binary-path`. Use `version` when the lab roles and their config file are prepared another way.

With `files`, the action rehearses one forward migration per run (plus its `U…` undo file). Fork pull requests get the analysis and artifacts, but no comment and no SARIF upload (read-only token). All inputs reach the action's scripts through environment variables.

## Migration sources: Flyway, Prisma, Drizzle

With `from` and `dir` the action reads the migrations in the tool's own layout instead of single files, and rehearses the pending migrations as one execution script, the way the tool runs them (transactions, batches, the tool's own statements). It runs:

1. `pgairlock lint --from <from> --dir <dir> [--tool-version …] [--pending …] [--prisma-parse …] --format sarif`
2. `pgairlock rehearse --from <from> --dir <dir> … --out <out-dir>/proof.json` (a `pgairlock.proof/v2` proof)
3. `pgairlock prove --proof <out-dir>/proof.json --format md` and `--format sarif`

The pull request comment is the rendered proof (same marker, updated in place) plus a count of lint findings per rule. The SARIF upload is one run with the lint findings and the proof's findings, each located at the file and line under `dir` where the statement was written. Lint errors fail the job like a red proof (exit code 1). A source rehearsal must produce a `pgairlock.proof/v2` document; anything else fails closed (exit code 5).

On a pull request the action compares `HEAD` with the base commit (`base-sha`, by default `github.event.pull_request.base.sha`; check out with `fetch-depth: 0`): when no file under `dir` changed (added, modified, deleted or renamed), it skips, sets the output `skipped` to `true`, publishes nothing and passes. A base it cannot compare with is an environment error, never a skip. Set `base-sha: ""` to always run.

```yaml
name: pgairlock
on:
  pull_request:            # never pull_request_target: the job runs pull request code
    paths: ["db/migration/**"]

permissions:
  contents: read
  pull-requests: write     # the proof comment
  security-events: write   # SARIF upload

jobs:
  proof:
    runs-on: ubuntu-latest
    services:
      postgres:
        image: postgres:17
        env:
          POSTGRES_PASSWORD: lab
        ports: ["5432:5432"]
        options: >-
          --health-cmd "pg_isready -U postgres" --health-interval 5s --health-timeout 5s --health-retries 10
    env:
      PGAIRLOCK_LAB_DSN: postgres://postgres:lab@localhost:5432/postgres?sslmode=disable
      PGAIRLOCK_LAB_PORT: "5432"
      PGAIRLOCK_TEMPLATE: myapp_tpl
    steps:
      - uses: actions/checkout@3d3c42e5aac5ba805825da76410c181273ba90b1 # v7.0.1
        with:
          fetch-depth: 0       # changed-migration detection compares with the base commit
      # Install pgairlock, run `pgairlock lab init` and create the template as in the example above.
      - uses: pgairlock/pgairlock/action@<commit-sha> # pin by SHA
        with:
          binary-path: ${{ runner.temp }}/bin/pgairlock
          from: flyway
          dir: db/migration
          tool-version: "13.13.0"
          fail-on: red
```

For Prisma Migrate use `from: prisma`, `dir: prisma/migrations` and the Prisma version as `tool-version` (for example `7.10.1`); for Drizzle Kit use `from: drizzle`, `dir: drizzle` (the `out` directory of `drizzle.config`) and the `drizzle-orm` version (for example `0.45.4`). Running the action more than once in a job needs a unique `artifact-name` per run.

With `from`/`dir` the "Changed migrations" step of the first example is not needed.
