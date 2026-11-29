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
    steps:
      - uses: actions/checkout@3d3c42e5aac5ba805825da76410c181273ba90b1 # v7.0.1
      - uses: pgairlock/pgairlock/action@<commit-sha> # pin by SHA
        with:
          version: v0.1.0          # or binary-path: ./bin/pgairlock for a binary built earlier in the job
          pattern: "migrations/**/*.sql"
          pg-version: "17"
          fail-on: red             # red | amber | never
```

Model keys are optional. If you pass one, expose it only to this step's environment; the action never forwards `GITHUB_TOKEN` to model calls.

## Inputs

| Input | Default | Meaning |
|---|---|---|
| `binary-path` | — | Executable built earlier in the job. Takes precedence over `version`. |
| `version` | — | Release tag; the archive is verified against the release `checksums.txt` before use. |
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
`pgairlock prove --json --out DIR --pg-version N -- FILE...` writes `DIR/proof.json`, `DIR/proof.md` (Markdown starting with the marker) and `DIR/pgairlock.sarif`, prints the envelope on stdout, and exits 0 green, 1 red or findings, 2 usage, 3 amber, 4 policy, 5 environment.

## Tests
`action/test/run-tests.sh` runs the scripts against a fake `pgairlock` that emits the fixture proofs and a fake `gh` that records API calls (no network, no database). An end-to-end test against the real CLI and a Postgres service follows once `pgairlock prove` exists.
