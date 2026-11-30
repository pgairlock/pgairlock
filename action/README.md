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
          gh release download v0.2.0 -R pgairlock/pgairlock -p pgairlock_0.2.0_linux_amd64.tar.gz -p checksums.txt
          sha256sum --check --ignore-missing checksums.txt
          tar -xzf pgairlock_0.2.0_linux_amd64.tar.gz pgairlock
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

v0.1 rehearses one forward migration per run (plus its `U…` undo file): pass the changed migration with `files`, not the whole history. The template must already contain the schema the migration expects, and every table the migration touches needs a sentinel row with primary key `id = 0` (the read and write probes use it). `pgairlock lab init` creates the least-privilege lab roles migrations run as; skip it and rehearsals fail with "lab roles not configured".

The action needs a pgairlock binary: set `binary-path` or `version`; with neither, it fails. `binary-path` takes precedence. With `version: v0.2.0` the action downloads `pgairlock_<version without v>_<os>_<arch>.tar.gz` for the runner (Linux or macOS, amd64 or arm64) from the GitHub release, checks it against the release `checksums.txt` and uses that binary. The example installs the binary itself and passes `binary-path`, because `pgairlock lab init` must run on the service before the action; use `version` when the lab roles and their config file are prepared another way. To run an unreleased commit, build it in the job (`go install github.com/pgairlock/pgairlock/cmd/pgairlock@<commit-sha>`) and pass `binary-path`.

Model keys are optional. If you pass one, expose it only to this step's environment; the action never forwards `GITHUB_TOKEN` to model calls.

## Inputs

| Input | Default | Meaning |
|---|---|---|
| `binary-path` | — | Executable built earlier in the job. Takes precedence over `version`. |
| `version` | — | Release tag (for example `v0.2.0`) to download for the runner platform; the archive is verified against the release `checksums.txt` before use. |
| `files` | — | Migration files separated by spaces or newlines (no glob expansion). Takes precedence over `pattern`. |
| `pattern` | `migrations/**/*.sql` | Bash globstar pattern (Linux runners). |
| `pg-version` | `17` | Postgres major version of the lab service. |
| `fail-on` | `red` | `red`: fail on red or lint findings. `amber`: also on amber. `never`: only on usage, policy or environment errors. |
| `comment` | `true` | Create or update one comment marked `<!-- pgairlock-proof -->`. |
| `sarif` | `true` | Upload SARIF (category `pgairlock`). |
| `github-token` | `github.token` | Used for the comment and release download. |

Outputs: `exit-code`, `verdict`, `out-dir`.

## Fork pull requests
Forks get the deterministic analysis and the artifacts, without secrets: GitHub gives fork workflows a read-only token, so the comment and the SARIF upload are skipped.

## Security
- Every input reaches the scripts through environment variables; no `${{ }}` expression appears inside a `run:` block (a test enforces this).
- File names starting with `-` are refused; `files` is never glob-expanded.
- An empty selection (a `files` input with only whitespace, or a `pattern` that matches nothing) is a usage error and fails the job whatever `fail-on` says: nothing was proven. Run the action only when migrations change, for example with `on.pull_request.paths`.
- Third-party actions are pinned by commit SHA.
- The comment is posted only when the markdown starts with the pgairlock marker, and only one bot comment with that marker is updated.

## CLI contract used by the action
`pgairlock prove --json --out DIR --pg-version N -- FILE...` lints every file, rehearses the single forward file (files whose name starts with `U` are undo files), writes `DIR/proof.json`, `DIR/proof.md` (Markdown starting with the marker) and `DIR/pgairlock.sarif`, prints the envelope on stdout, and exits 0 green, 1 red or lint errors, 2 usage, 3 amber, 4 policy (for example a DSN that is not the local lab), 5 environment. The lab comes from `PGAIRLOCK_LAB_DSN`, `PGAIRLOCK_LAB_PORT` and `PGAIRLOCK_TEMPLATE` (or the flags `--lab-dsn`, `--lab-port`, `--template`).

## Tests
`action/test/run-tests.sh` runs the scripts against a fake `pgairlock` that emits the fixture proofs and a fake `gh` that records API calls (no network, no database). It also runs Go tests that parse `action.yml`, guard workflow/example permissions and triggers, and execute the local action steps for a same-repo PR with `comment: "true"`, checking the red comment body before Decide fails. Remote artifact/SARIF uploads are covered structurally; the existing `action-e2e` CI job exercises the real CLI with Postgres. Run `scripts/check-workflows.sh` for the workflow/example guard alone.
