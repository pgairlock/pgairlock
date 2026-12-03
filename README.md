<h1 align="center">
  <picture>
    <source media="(prefers-color-scheme: dark)" srcset="docs/assets/logo/wordmark-dark.svg">
    <source media="(prefers-color-scheme: light)" srcset="docs/assets/logo/wordmark.svg">
    <img alt="pgairlock" src="docs/assets/logo/wordmark.svg" height="64">
  </picture>
</h1>

**Rehearse every Postgres migration on a clone, attack it, and approve only the proof.**

[![ci](https://github.com/pgairlock/pgairlock/actions/workflows/ci.yml/badge.svg)](https://github.com/pgairlock/pgairlock/actions/workflows/ci.yml)
[![release](https://img.shields.io/github/v/release/pgairlock/pgairlock)](https://github.com/pgairlock/pgairlock/releases)
[![license](https://img.shields.io/github/license/pgairlock/pgairlock)](LICENSE)

A migration that passes code review and linting can still stall production: a plain `CREATE INDEX` blocks every write to the table until the build ends, and nobody measures that before the change ships. pgairlock runs the migration on a clone of a local lab database while probes read and write every touched table, attacks it with a catalog of failure scenarios, and writes a **Change Proof** with a red, amber or green verdict computed by code. A DBA who is not the author approves that exact proof; coding agents can propose and rehearse, never approve.

## A red proof and its fix

Railway's [incident of 2025-10-28](https://pgairlock.github.io/pgairlock/gallery/railway-2025-10-28/) added a column with an index built without `CONCURRENTLY`. The [failure gallery](lab/gallery/railway-2025-10-28/) reproduces it on 1,000,000 synthetic rows; both proofs are committed:

<!-- proof: docs/gallery/railway-2025-10-28/proofs/incident.json docs/gallery/railway-2025-10-28/proofs/fixed.json -->
| | [`V1__incident.sql`](lab/gallery/railway-2025-10-28/V1__incident.sql): plain `CREATE INDEX` | [`V2__fixed.sql`](lab/gallery/railway-2025-10-28/V2__fixed.sql): `CREATE INDEX CONCURRENTLY`, `lock_timeout = '50ms'` |
|---|---|---|
| Verdict | **red: do not approve** | **green: evidence holds** |
| Write probe lock wait (budget 200 ms) | 2,160.454–2,171.203 ms (O-11) | 0–1.812 ms (O-11) |
| Read probe lock wait (budget 200 ms) | 2,161.425–2,169.4 ms (O-9) | 0–2.269 ms (O-9) |
| Attacks | ATK-005b broke: a 1,098 ms write stall during a 1,093 ms index build; ATK-005a broke: reads waited 5,935 ms behind a 5 s reader | ATK-003 held: 0 invalid indexes after an interrupted build; ATK-005a held: reads waited 43 ms, the `ALTER` gave up with 55P03 |
| Proof | [incident.md](docs/gallery/railway-2025-10-28/proofs/incident.md) · [json](docs/gallery/railway-2025-10-28/proofs/incident.json) | [fixed.md](docs/gallery/railway-2025-10-28/proofs/fixed.md) · [json](docs/gallery/railway-2025-10-28/proofs/fixed.json) |

One rehearsal each, PostgreSQL 17.12 in Docker Desktop on an Apple M4, 2026-12-02. These are lab numbers under pgairlock's probe workload, not the incident's numbers or a production measurement.

## Install

Release binaries for Linux, macOS and Windows (amd64, arm64) come with `checksums.txt`, SBOMs and build provenance. This downloads the latest release:

```sh
# Linux amd64; use darwin_arm64, linux_arm64, … for other platforms (Windows archives are .zip)
gh release download -R pgairlock/pgairlock -p 'pgairlock_*_linux_amd64.tar.gz' -p checksums.txt
sha256sum --check --ignore-missing checksums.txt     # macOS: shasum -a 256 --check --ignore-missing checksums.txt
tar -xzf pgairlock_*_linux_amd64.tar.gz pgairlock && sudo mv pgairlock /usr/local/bin/
```

Also: the container image `ghcr.io/pgairlock/pgairlock:<version>` (distroless, non-root), or from source with Go 1.27+: `go build -o bin/pgairlock ./cmd/pgairlock`. Homebrew, npm and pip packages are coming ([#235](https://github.com/pgairlock/pgairlock/issues/235)).

The latest release is v0.2.0. `pgairlock doctor`, migration sources (`--from`), the GitLab component and lock-wait budgets are on `main` and not released yet; build from source to use them now.

## 60-second demo

Needs Docker, the `pgairlock` binary and a clone of this repository (the demo migrations are in [`docs/demo/`](docs/demo/)). The lab may run PostgreSQL 14 to 18; the demo uses 17.

```sh
# 1. The lab: a local Postgres that only pgairlock talks to (127.0.0.1:55432 is the default lab port).
docker run -d --name pgairlock-lab -p 127.0.0.1:55432:5432 -e POSTGRES_PASSWORD=lab postgres:17 -c log_lock_waits=on -c deadlock_timeout=10ms
until docker exec pgairlock-lab pg_isready -h 127.0.0.1 -U postgres; do sleep 1; done

# 2. Demo template (2,000,000 rows) and the least-privilege lab roles (~/.config/pgairlock/lab.json).
pgairlock lab init

# 3. Lint, rehearse and read the proof of a plain CREATE INDEX.
pgairlock lint docs/demo/V7__customer_idx.sql
pgairlock rehearse --file docs/demo/V7__customer_idx.sql --out proof.json
pgairlock prove --proof proof.json --format md

# 4. The fixed migration: CREATE INDEX CONCURRENTLY in a no-transaction file.
pgairlock rehearse --file docs/demo/V8__customer_idx.sql --out green.json
```

<!-- exit-codes -->
`lint`, `rehearse` and `prove` exit with the verdict: 0 green, 1 red or lint errors, 3 amber (2 usage, 4 refused, 5 environment). Stall values depend on the machine. If a step fails, `pgairlock doctor` checks the lab read-only and prints a fix for each problem. If port 55432 is taken, publish another port and `export PGAIRLOCK_LAB_PORT=55433 PGAIRLOCK_LAB_DSN='postgres://postgres:lab@127.0.0.1:55433/postgres?sslmode=disable'`. `docker rm -f -v pgairlock-lab` removes the lab.

The [quickstart](https://pgairlock.github.io/pgairlock/quickstart/) continues with your own schema as the template.

## How it works

1. **Clone**: a fresh database from a lab template (the demo template or your own schema with representative data, never production data).
2. **Rehearse**: the migration runs exactly as written, as a least-privilege role, while read and write probes hit each touched table every 10 ms. Stall budgets (200 ms by default) judge the longest lock wait of a probe.
3. **Attack**: the plan of each statement decides which attacks run, each on its own clone: queries of the previous application version, a long reader in front of an `ALTER`, writes during an index build, an interrupted `CREATE INDEX CONCURRENTLY`, a rollback with the undo file.
4. **Prove**: numbered observations, invariants, attacks as "tried, expected, got", and a list of what was not checked, bound to a manifest of the inputs. The verdict is computed by code; a model may add notes that cite observations, never the verdict.
5. **Approve**: in the console or REST API, by a DBA who is not the author. Editing the SQL makes the proof stale.

More: [how it works](https://pgairlock.github.io/pgairlock/how-it-works/) (what it catches, components), [how it compares](https://pgairlock.github.io/pgairlock/how-it-works/#how-it-compares) to Squawk, strong_migrations, Atlas, pgroll and Database Lab Engine, [lint rules](https://pgairlock.github.io/pgairlock/reference/rules/pga001/), [attacks](https://pgairlock.github.io/pgairlock/reference/attacks/atk-001/), [CLI reference](https://pgairlock.github.io/pgairlock/reference/cli/).

## Migration sources, CI and agents

- **Migration sources.** `lint`, `plan` and `rehearse` read a Flyway, Prisma Migrate or Drizzle Kit migrations directory and run it the way that tool does (transactions, statement splitting, pending selection): `pgairlock rehearse --from flyway --tool-version 13.13.0 --dir db/migration --out proof.json`. See [Flyway](https://pgairlock.github.io/pgairlock/reference/sources/flyway/), [Prisma](https://pgairlock.github.io/pgairlock/reference/sources/prisma/), [Drizzle](https://pgairlock.github.io/pgairlock/reference/sources/drizzle/).
- **GitHub Action.** Rehearses changed migrations, comments the proof on the pull request and uploads SARIF: [GitHub Action](https://pgairlock.github.io/pgairlock/github-action/), [`action/`](action/).
- **GitLab CI.** A CI/CD component that posts the proof as a merge request note and a Code Quality report: [GitLab CI](https://pgairlock.github.io/pgairlock/gitlab-ci/), [`gitlab/`](gitlab/).
- **MCP for coding agents.** `pgairlock mcp` serves propose-only tools (lint, propose, rehearse, read proofs; no approve or apply). `claude mcp add pgairlock -- pgairlock mcp` for Claude Code; see [MCP](https://pgairlock.github.io/pgairlock/mcp/) for Codex and Cursor, and the [`safe-postgres-migrations`](skills/safe-postgres-migrations/) skill.

## Failure gallery

[Public Postgres migration incidents](https://pgairlock.github.io/pgairlock/gallery/), each reproduced with the incident's migration (red) and a fix (green). CI rehearses every case on each integration run and fails when pgairlock stops catching the incident or starts flagging the fix. The [e-commerce case study](docs/case-studies/ecommerce-migrations.md) rehearses three migrations adapted from an open-source platform before and after fixing them.

## Status

Early: the latest release is [v0.2.0](.github/release-notes/v0.2.0.md); `main` becomes v0.3.0. Release notes and limitations of each version are in [`.github/release-notes/`](.github/release-notes/).

- **PostgreSQL 14 to 18.** CI runs the integration suite on each of the five majors; `pgairlock doctor` warns outside that range.
- **Measured:** the longest heavyweight-lock wait of each read and write probe against per-table budgets (`lock_wait/v1` on `main`; total probe latency is recorded, not budgeted), row counts and checksums before and after, and the attack outcomes.
- **Limits:** a proof is **evidence from this workload on this clone**, not a guarantee about production. The workload is synthetic (the probes, plus an optional declared workload replayed on the clone), the data is the lab template, and the engine connects only to a lab on `127.0.0.1`/`localhost`. Stalls not caused by lock waits (I/O, CPU, LWLocks) are observed but not budgeted, and only the tables the plan reports are probed. Each proof lists what it did not check.

Security model: [security](https://pgairlock.github.io/pgairlock/security/), [security-notes.md](security-notes.md) (the tests behind each claim), [SECURITY.md](SECURITY.md) for reporting.

<details>
<summary>Console demo (docker compose)</summary>

The console and REST API run change requests, budgets and DBA approval. Everything listens on `127.0.0.1` only. The compose file starts its own lab on port 55432: stop the `pgairlock-lab` container first, or set `PGAIRLOCK_LAB_PORT`.

```sh
export PGAIRLOCK_SECRET_KEY="$(openssl rand -base64 32)"   # seals stored connection DSNs
export PGAIRLOCK_DEMO_PASSWORD='choose-a-password'          # for the three demo accounts
docker compose up --build
```

Open <http://127.0.0.1:8080/console/> and sign in as `dev@demo.test`, `dba@demo.test` or `dba2@demo.test`. The `init` service runs `pgairlock lab init` on the compose lab and seeds a team `demo` and a project `orders` with `pgairlock admin`. Approval needs an environment in the project, which a DBA adds in the console. `docker compose down -v` removes the lab, the lab config and the console state. Screenshots: [`docs/assets/console/`](docs/assets/console/).

</details>

## Contributing

[CONTRIBUTING.md](CONTRIBUTING.md) for the workflow, [AGENTS.md](AGENTS.md) for the rules, validation commands and task router. Every rule and attack ships with a `bad` and a `good` fixture.

## License

[Apache-2.0](LICENSE)
