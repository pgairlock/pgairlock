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
          gh release download v0.1.1 -R pgairlock/pgairlock -p pgairlock_0.1.1_linux_amd64.tar.gz -p checksums.txt
          sha256sum --check --ignore-missing checksums.txt
          tar -xzf pgairlock_0.1.1_linux_amd64.tar.gz pgairlock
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
| `version` | — | Release tag (for example `v0.1.1`) to download for the runner (Linux or macOS, amd64 or arm64); the archive is verified against `checksums.txt`. |
| `files` | — | Changed migration files (no glob expansion). |
| `pattern` | `migrations/**/*.sql` | Bash globstar pattern when `files` is empty. |
| `pg-version` | `17` | Expected Postgres major version of the lab. |
| `fail-on` | `red` | `red`, `amber` or `never` (usage, policy and environment errors always fail). |
| `comment` | `true` | One comment marked `<!-- pgairlock-proof -->`, updated in place. |
| `sarif` | `true` | Upload SARIF to code scanning. |
| `artifact-name` | `pgairlock-proof` | Unique per run when the action runs more than once in a job. |

Outputs: `exit-code`, `verdict`, `out-dir`.

Set `binary-path` or `version`; with neither, the action fails. `pgairlock lab init` creates the least-privilege lab roles and must run before the action, so the example installs the release binary in a step and passes `binary-path`. Use `version` when the lab roles and their config file are prepared another way.

v0.1 rehearses one forward migration per run (plus its `U…` undo file). Fork pull requests get the analysis and artifacts, but no comment and no SARIF upload (read-only token). All inputs reach the action's scripts through environment variables.
