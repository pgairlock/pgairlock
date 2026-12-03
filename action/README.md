# pgairlock GitHub Action

Rehearses the migrations of a pull request on a clone of your lab template, runs the attack catalog, and posts the Change Proof: one pull request comment (updated in place), workflow artifacts (`proof.json`, `proof.md`, `pgairlock.sarif`) and code scanning results. The proof is **evidence from this workload on this clone**, not a guarantee for production.

Order of steps: analyze → record the exit code → upload artifacts and SARIF → comment → **then** fail according to `fail-on`. A red proof is always visible before the job turns red.

## Example workflow

```yaml
name: pgairlock
on:
  pull_request:            # never pull_request_target: the job checks out and runs PR code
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
      PGAIRLOCK_LAB_PORT: "5432"           # the service port is the lab port
      PGAIRLOCK_TEMPLATE: myapp_tpl         # your lab template (see below)
    steps:
      - uses: actions/checkout@3d3c42e5aac5ba805825da76410c181273ba90b1 # v7.0.1
        with:
          fetch-depth: 0
      # The release binary, verified against checksums.txt. `pgairlock lab init` needs it before the action runs.
      - name: Install pgairlock
        env:
          GH_TOKEN: ${{ github.token }}
        run: |
          mkdir -p "$RUNNER_TEMP/bin" && cd "$RUNNER_TEMP/bin"
          gh release download v0.3.0 -R pgairlock/pgairlock -p pgairlock_0.3.0_linux_amd64.tar.gz -p checksums.txt
          sha256sum --check --ignore-missing checksums.txt
          tar -xzf pgairlock_0.3.0_linux_amd64.tar.gz pgairlock
      - name: Lab roles (and the demo template) on the service
        run: '"$RUNNER_TEMP/bin/pgairlock" lab init --rows 100000'
      - name: Your template
        run: |
          psql "$PGAIRLOCK_LAB_DSN" -c 'CREATE DATABASE myapp_tpl'
          psql "postgres://postgres:lab@localhost:5432/myapp_tpl" -f lab/template.sql   # schema + fixture data + sentinel rows (id = 0)
          psql "$PGAIRLOCK_LAB_DSN" -c 'ALTER DATABASE myapp_tpl IS_TEMPLATE true ALLOW_CONNECTIONS false'
      - name: Changed migrations
        id: changed
        run: echo "files=$(git diff --name-only --diff-filter=AM origin/${GITHUB_BASE_REF}...HEAD -- 'migrations/*.sql' | tr '\n' ' ')" >> "$GITHUB_OUTPUT"
      - uses: pgairlock/pgairlock/action@<commit-sha> # pin by SHA
        with:
          binary-path: ${{ runner.temp }}/bin/pgairlock
          files: ${{ steps.changed.outputs.files }}
          pg-version: "17"
          fail-on: red             # red | amber | never
```

With `files`, the action rehearses one forward migration per run (plus its `U…` undo file): pass the changed migration with `files`, not the whole history. The template must already contain the schema the migration expects, and every table the migration touches needs a sentinel row with primary key `id = 0` (the read and write probes use it). `pgairlock lab init` creates the least-privilege lab roles migrations run as; skip it and rehearsals fail with "lab roles not configured".

The action needs a pgairlock binary: set `binary-path` or `version`; with neither, it fails. `binary-path` takes precedence. With `version: v0.3.0` the action downloads `pgairlock_<version without v>_<os>_<arch>.tar.gz` for the runner (Linux or macOS, amd64 or arm64) from the GitHub release, checks it against the release `checksums.txt` and uses that binary. The example installs the binary itself and passes `binary-path`, because `pgairlock lab init` must run on the service before the action; use `version` when the lab roles and their config file are prepared another way. To run an unreleased commit, build it in the job (`go install github.com/pgairlock/pgairlock/cmd/pgairlock@<commit-sha>`) and pass `binary-path`.

Model keys are optional. If you pass one, expose it only to this step's environment; the action never forwards `GITHUB_TOKEN` to model calls.

## Inputs

| Input | Default | Meaning |
|---|---|---|
| `binary-path` | — | Executable built earlier in the job. Takes precedence over `version`. |
| `version` | — | Release tag (for example `v0.3.0`) to download for the runner platform; the archive is verified against the release `checksums.txt` before use. |
| `files` | — | Migration files separated by spaces or newlines (no glob expansion). Takes precedence over `pattern`. |
| `pattern` | `migrations/**/*.sql` | Bash globstar pattern (Linux runners). |
| `from` | — | Migration tool: `flyway`, `prisma` or `drizzle`. With `dir`, rehearse the tool's pending migrations as the tool runs them (see below). Exclusive with `files`. |
| `dir` | — | The tool's migrations directory, relative to the repository root. |
| `tool-version` | — | With `from`: the version of the tool that runs the migrations (for example `13.13.0`; for Drizzle the `drizzle-orm` version). |
| `pending` | `all` | With `from`: `all` or `after:<id>` (passed as `--pending`). |
| `prisma-parse` | — | With `from: prisma`: `split` or `whole`, a declared fact about Prisma's parser (the proof is at best amber). |
| `base-sha` | pull request base | With `from`/`dir`: the commit changed-migration detection compares with. Empty: always run. |
| `pg-version` | `17` | Postgres major version of the lab service. |
| `fail-on` | `red` | `red`: fail on red or lint findings. `amber`: also on amber. `never`: only on usage, policy or environment errors. |
| `comment` | `true` | Create or update one comment marked `<!-- pgairlock-proof -->`. |
| `sarif` | `true` | Upload SARIF (category `pgairlock`). |
| `github-token` | `github.token` | Used for the comment and release download. |

Outputs: `exit-code`, `verdict`, `out-dir`, `skipped`.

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

## Fork pull requests
Forks get the deterministic analysis and the artifacts, without secrets: GitHub gives fork workflows a read-only token, so the comment and the SARIF upload are skipped.

## Security
- Every input reaches the scripts through environment variables; no `${{ }}` expression appears inside a `run:` block (a test enforces this).
- File names and `from`/`dir`/`tool-version`/`pending`/`prisma-parse` values starting with `-` are refused; `files` is never glob-expanded; values reach pgairlock as `--flag=value`.
- An empty selection (a `files` input with only whitespace, or a `pattern` that matches nothing) is a usage error and fails the job whatever `fail-on` says: nothing was proven. Run the action only when migrations change, for example with `on.pull_request.paths`.
- Third-party actions are pinned by commit SHA.
- The comment is posted only when the markdown starts with the pgairlock marker, and only one bot comment with that marker is updated.

## CLI contract used by the action
`pgairlock prove --json --out DIR --pg-version N -- FILE...` lints every file, rehearses the single forward file (files whose name starts with `U` are undo files), writes `DIR/proof.json`, `DIR/proof.md` (Markdown starting with the marker) and `DIR/pgairlock.sarif`, prints the envelope on stdout, and exits 0 green, 1 red or lint errors, 2 usage, 3 amber, 4 policy (for example a DSN that is not the local lab), 5 environment. The lab comes from `PGAIRLOCK_LAB_DSN`, `PGAIRLOCK_LAB_PORT` and `PGAIRLOCK_TEMPLATE` (or the flags `--lab-dsn`, `--lab-port`, `--template`).

With `from`/`dir` the action uses `pgairlock lint --from … --dir … --format sarif`, `pgairlock rehearse --json --from … --dir … --pg-version N --out FILE` and `pgairlock prove --proof FILE --format md|sarif` (see above); no other flag.

## Tests
`action/test/run-tests.sh` runs the scripts against a fake `pgairlock` that emits the fixture proofs and a fake `gh` that records API calls (no network, no database). It also runs Go tests that parse `action.yml`, guard workflow/example permissions and triggers, and execute the local action steps for a same-repo PR with `comment: "true"`, checking the red comment body before Decide fails. Remote artifact/SARIF uploads are covered structurally; the existing `action-e2e` CI job exercises the real CLI with Postgres. Run `scripts/check-workflows.sh` for the workflow/example guard alone.
