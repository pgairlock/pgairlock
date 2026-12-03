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
[![go](https://img.shields.io/github/go-mod/go-version/pgairlock/pgairlock)](go.mod)

An open alternative to Redgate-style change review for PostgreSQL. pgairlock runs a migration on a fresh clone of a lab template with millions of rows, measures how long reads and writes stall, attacks it with a catalog of failure scenarios, and writes a **Change Proof**. A DBA who is not the author approves that exact proof. Coding agents can propose and rehearse migrations, but never approve them.

![Terminal: a plain CREATE INDEX rehearses red with a 739 ms write stall, the CONCURRENTLY version rehearses green with 2.5 ms](docs/assets/demo.gif)

*Plain `CREATE INDEX` on 5,000,000 rows: 738.677 ms write stall against a 200 ms budget, red. `CREATE INDEX CONCURRENTLY`: 2.473 ms, green. Recorded with [`docs/demo/record.sh`](docs/demo/record.sh) on a local lab (Postgres 17); [MP4](docs/assets/demo.mp4).*

![Terminal: pgairlock lint prints each finding with a fix line; pgairlock diff derives DDL from two schema dumps with its operation, lock and lint findings](docs/assets/lint-diff.gif)

*`pgairlock lint` and `pgairlock diff`, offline: findings with their safe alternatives, and derived DDL with its plan and findings. Recorded with `docs/demo/record.sh lint-diff`.*

- **Measured, not guessed.** Read and write probes hit every touched table every 10 ms while the migration runs; stalls are compared with per-table budgets (200 ms by default).
- **Attacked, not just linted.** Old application queries, a long reader in front of the `ALTER`, writes during an index build, an interrupted `CREATE INDEX CONCURRENTLY`, a rollback with the undo file.
- **The verdict is code.** Green, amber (incomplete evidence) or red, computed from numbered observations. Every proof lists what was not checked.
- **Approval binds to evidence.** The approval binds the proof digest and manifest; editing the SQL makes the proof stale. The author cannot approve, and agent tokens and MCP have no approve tool.

**Contents:** [How it works](#how-it-works) · [What it catches](#what-it-catches) · [Install](#install) · [60-second demo](#60-second-demo) · [How it looks](#how-it-looks) · [Components](#components) · [How it compares](#how-it-compares) · [Real-world example](#real-world-example) · [Security model](#security-model) · [Status and limitations](#status-and-limitations)

## How it works

```mermaid
flowchart LR
    M[Migration<br/>V.sql + optional undo U.sql] --> C[Fresh clone of<br/>the lab template]
    C --> R[Run under 10 ms<br/>read/write probes]
    R --> A[Attack catalog<br/>ATK-001 003 004 005a 005b]
    A --> D[Row counts and checksums<br/>before vs after]
    D --> P[Change Proof<br/>verdict computed by code]
    P --> H{DBA who is<br/>not the author}
    H -->|approves this exact proof| OK[Approved]
    AG[Author or agent] -. cannot approve .-> H
```

1. **Clone**: a new database from a lab template (2,000,000 rows by default, or your own schema and data).
2. **Run**: the migration runs as a least-privilege role while probes measure read and write stalls on each touched table.
3. **Attack**: the plan of each statement decides which attacks are required; they run on their own clones.
4. **Compare**: row counts and table checksums before and after; declared changes (`row_count_delta`, `column_changed`) are checked against the declaration.
5. **Prove**: numbered observations, invariant verdicts and a not-checked list, bound to a manifest of the inputs. A model may add notes that cite observation IDs; it never decides the verdict.
6. **Approve**: in the console or API, by a DBA who did not author the change.

## What it catches

| Risk | Example | How pgairlock detects it | Verdict |
|---|---|---|---|
| Write stall during an index build | plain `CREATE INDEX` on a busy table | measured write stall over budget; [ATK-005b](pkg/engine/attack/atk005b/doc.md); lint [PGA001](pkg/engine/lint/rules/pga001/doc.md) | red |
| Lock convoy behind a long reader | `ALTER TABLE` without a short `lock_timeout` | [ATK-005a](pkg/engine/attack/atk005a/doc.md) holds a reader open, measures the reads queued behind the `ALTER`; lint [PGA006](pkg/engine/lint/rules/pga006/doc.md) | red |
| Lock on a second table | `ADD FOREIGN KEY` | the plan requires a write series on the table and the referenced table (SHARE ROW EXCLUSIVE); PGA006 | red over budget; amber if a locked table is unobserved |
| Unique index under ACCESS EXCLUSIVE | `ADD CONSTRAINT … UNIQUE` without `USING INDEX` | plan models it, ATK-005a and read/write stalls required; PGA001 suggests `CREATE UNIQUE INDEX CONCURRENTLY` + `USING INDEX` | red |
| Old application breaks | rename or drop a column, new `NOT NULL` column an old `INSERT` omits | [ATK-001](pkg/engine/attack/atk001/doc.md) runs the previous version's queries ([lab/queries/v1](lab/queries/v1)), e.g. `42703`, `23502`; lint [PGA008](pkg/engine/lint/rules/pga008/doc.md), [PGA009](pkg/engine/lint/rules/pga009/doc.md), [PGA010](pkg/engine/lint/rules/pga010/doc.md) | red |
| Data loss | undeclared `DELETE` or `UPDATE` | `rows_preserved` and `data_preserved` from counts and checksums; a declared transformation is checked, and what it leaves uncompared is listed as not checked | red (declared and held: green) |
| Irreversible change | undo file that does not restore schema or data | [ATK-004](pkg/engine/attack/atk004/doc.md) applies V then U on a twin clone and diffs schema and data | red; inconclusive without an undo file |
| Interrupted concurrent build | cancelled `CREATE INDEX CONCURRENTLY` leaves an invalid index | [ATK-003](pkg/engine/attack/atk003/doc.md) cancels mid-build, repairs, counts invalid indexes; lint [PGA007](pkg/engine/lint/rules/pga007/doc.md) | red |
| Statement outside the model | a `DO` block, `COMMENT ON` | listed as unknown in the plan | amber |

Lint findings print a `fix:` line with the safe alternative and never decide the verdict.

## Install

Release binaries (Linux, macOS, Windows; amd64 and arm64) come with `checksums.txt`, SBOMs and build provenance:

```sh
# Linux amd64; replace with darwin_arm64, linux_arm64, … as needed
gh release download v0.2.0 -R pgairlock/pgairlock -p 'pgairlock_0.2.0_linux_amd64.tar.gz' -p checksums.txt
sha256sum --check --ignore-missing checksums.txt     # macOS: shasum -a 256 --check --ignore-missing checksums.txt
tar -xzf pgairlock_0.2.0_linux_amd64.tar.gz pgairlock && sudo mv pgairlock /usr/local/bin/
```

Container image (distroless, non-root):

```sh
docker run --rm ghcr.io/pgairlock/pgairlock:0.2.0 --help
```

From source (Go 1.27+): `go build -o bin/pgairlock ./cmd/pgairlock`. `scripts/build-console.sh` builds the binary with the web console embedded.

## 60-second demo

Needs Docker and the `pgairlock` binary. The lab may run PostgreSQL 14, 15, 16, 17 or 18 (the supported range; the demo uses 17). From a clone of this repository (the demo migrations are in [`docs/demo/`](docs/demo/)):

```sh
# 1. The lab: a local Postgres only pgairlock talks to (127.0.0.1:55432 is the default lab port).
docker run -d --name pgairlock-lab -p 127.0.0.1:55432:5432 -e POSTGRES_PASSWORD=lab postgres:17
until docker exec pgairlock-lab pg_isready -U postgres; do sleep 1; done

# 2. Demo template (2,000,000 rows) and the least-privilege lab roles (~/.config/pgairlock/lab.json).
pgairlock lab init

# 3. Lint, rehearse and read the proof of the naive migration.
pgairlock lint docs/demo/V7__customer_idx.sql
pgairlock rehearse --file docs/demo/V7__customer_idx.sql --out proof.json
pgairlock prove --proof proof.json --format md

# 4. The fixed migration (CREATE INDEX CONCURRENTLY in a no-transaction file) rehearses green.
pgairlock rehearse --file docs/demo/V8__customer_idx.sql --out green.json
```

Step 3's lint prints each finding with its fix:

<!-- output: pgairlock lint docs/demo/V7__customer_idx.sql -->
```text
docs/demo/V7__customer_idx.sql:1: PGA001 error: CREATE INDEX on public.customer_interactions without CONCURRENTLY blocks writes for the whole build
  fix: use CREATE INDEX CONCURRENTLY in a file whose first line is -- pgairlock:no-transaction
docs/demo/V7__customer_idx.sql:1: PGA006 error: SHARE lock on public.customer_interactions without a lock_timeout in force
  fix: add SET lock_timeout = '100ms' (below the table's stall budget, 200 ms by default: queries queued behind the lock wait the whole lock_timeout; SET LOCAL inside a transaction) before the statement and retry on SQLSTATE 55P03
1 file(s), 2 finding(s)
```

<!-- exit-codes -->
`lint`, `rehearse` and `prove` exit with the verdict: 0 green, 1 red or lint errors, 3 amber (2 usage, 4 refused, 5 environment). Stall values depend on the machine and table size; on the default 2M-row template a plain index build usually stalls writes for a few hundred ms.

If port 55432 is taken: `export PGAIRLOCK_LAB_PORT=55433 PGAIRLOCK_LAB_DSN='postgres://postgres:lab@127.0.0.1:55433/postgres?sslmode=disable'`.

<details>
<summary>Your own schema</summary>

Load your schema and representative (never production) data into a database on the lab, make it a template and pass `--template`:

```sh
psql "postgres://postgres:lab@127.0.0.1:55432/postgres" -c 'CREATE DATABASE myapp_tpl'
psql "postgres://postgres:lab@127.0.0.1:55432/myapp_tpl" -f schema-and-fixtures.sql
# every table a migration touches needs a sentinel row with primary key id = 0 (fill required columns too):
# the read and write probes use it
psql "postgres://postgres:lab@127.0.0.1:55432/myapp_tpl" -c "INSERT INTO orders (id, note) VALUES (0, 'sentinel')"
psql "postgres://postgres:lab@127.0.0.1:55432/postgres" -c 'ALTER DATABASE myapp_tpl IS_TEMPLATE true ALLOW_CONNECTIONS false'
pgairlock rehearse --template myapp_tpl --file migrations/V2__add_status.sql --out proof.json
```

`pgairlock lab init` must have run once on the lab: it creates the roles migrations run as (they never run as the admin). Previous-version queries for ATK-001 go in a directory passed with `--queries`; an undo file with `--undo` enables ATK-004.

</details>

<details>
<summary>Console demo (docker compose)</summary>

Everything listens on `127.0.0.1` only. The compose file starts its own lab on port 55432: stop the `pgairlock-lab` container first, or set `PGAIRLOCK_LAB_PORT`.

```sh
export PGAIRLOCK_SECRET_KEY="$(openssl rand -base64 32)"   # seals stored connection DSNs
export PGAIRLOCK_DEMO_PASSWORD='choose-a-password'          # for the three demo accounts
docker compose up --build
```

Open <http://127.0.0.1:8080/console/> and sign in as `dev@demo.test`, `dba@demo.test` or `dba2@demo.test`. The `init` service runs `pgairlock lab init` on the compose lab and seeds a team `demo` (one developer, two DBAs) and a project `orders` with `pgairlock admin` (there is no HTTP admin). Changes proposed on `orders` are linted and rehearsed on a clone and get a real Change Proof. Approval needs an environment in the project, which a DBA adds in the console. `docker compose down -v` removes the lab, the lab config and the console state.

Without Docker: `scripts/build-console.sh`, then `pgairlock admin migrate`, seed with `pgairlock admin …`, and `pgairlock serve` (`PGAIRLOCK_DATABASE_URL`, `PGAIRLOCK_SECRET_KEY`; `--insecure-cookies` for plain HTTP on localhost, `--hsts` only behind TLS).

</details>

## How it looks

Screens from a local `pgairlock serve` with the real rehearsal engine (5,000,000 rows in `customer_interactions`, 200 ms budgets).

![A developer creates a change request with a plain CREATE INDEX, sees lint findings PGA001 and PGA006, rehearses it and gets a red proof](docs/assets/console/propose-lint-rehearse.gif)

*Propose, lint, rehearse: a plain `CREATE INDEX` lands on a red proof (the ~19 s rehearsal wait is cut).*

![Red proof of CR-2: write stall 849 ms against a 200 ms budget, ATK-005b broke, decision panel says approval is not possible](docs/assets/console/proof-red.png)

*Red: 849 ms write stall against 200 ms, ATK-005b broke. Each reason links to its observation.*

![Attack cards of CR-8: ATK-001 broke with 42703 column "name" does not exist, ATK-004 inconclusive without an undo file, ATK-005a held](docs/assets/console/proof-red-old-query-attacks.png)

*A column rename breaks a previous-version query (ATK-001, `42703`) although the stalls stayed within budget.*

![Amber proof of CR-3: one statement is not modeled by the plan, so the evidence is incomplete](docs/assets/console/proof-amber.png)

*Amber: `COMMENT ON COLUMN` is outside the plan's model; approval needs an exception with a reason.*

![DBA dba@demo.test approves CR-1: the confirmation shows the proof digest, manifest and environment and requires typing the change id](docs/assets/console/dba-approve.gif)

*A DBA approves a green proof; the approval binds the proof digest, manifest and target environment.*

![CR-6 authored by a DBA: Approve is disabled with the reason "You authored this change. Another DBA must approve it."](docs/assets/console/author-cannot-approve.png)

*Authors cannot approve their own change, even as a DBA; disabled actions always say why.*

<details>
<summary>More screenshots: change queue, green proof, full proof page, approval confirmation, team isolation, budgets, dark theme</summary>

![Change queue listing change requests with red, amber and green verdicts and their statuses](docs/assets/console/change-queue.png)

![Green proof of CR-1: all four required invariants and one required attack held, write stall 18 ms](docs/assets/console/proof-green.png)

![Red proof of CR-8: renaming customers.name breaks old_app_queries_ok, ATK-001 broke](docs/assets/console/proof-red-old-query.png)

![Full red proof page with the plan, invariants table, ATK-005b attack card with tried, expected and got, warnings, not-checked list and all 25 observations](docs/assets/console/proof-red-full.png)

![Approval confirmation for CR-1 listing version, verdict, proof digest, manifest sha and the staging environment](docs/assets/console/approve-confirm.png)

![A DBA of another team opens CR-1 and gets "Change request not found"](docs/assets/console/team-isolation.png)

![Lock budgets of the billing project: read stall 300 ms and write stall 500 ms on public.customers, with a form to set another budget](docs/assets/console/budgets.png)

![CR-4 approved: green proof, status Approved, decision actions disabled with "Nothing to decide"](docs/assets/console/approved.png)

![Sign-in form with email and password](docs/assets/console/sign-in.png)

![Red proof of CR-2 in the dark theme](docs/assets/console/proof-red-dark.png)

</details>

## Components

![Architecture: entry points (CLI, console and REST API, MCP for agents, GitHub Action) feed the application and policy layer, which drives the engine (plan and lint, clone of the lab template, rehearsal with probes, attack catalog, correctness trial); the engine produces a Change Proof that is rendered as JSON, Markdown and SARIF and approved by a DBA. Only the lab Postgres is ever connected.](docs/assets/architecture.svg)

| Part | Path | What it does |
|---|---|---|
| CLI | [`cmd/pgairlock`](cmd/pgairlock), [`internal/cli`](internal/cli) | `lint`, `plan`, `rehearse`, `prove`, `diff`, `lab init`, `serve`, `mcp`, `admin`; `--json` uses one shared envelope |
| Plan | [`pkg/engine/plan`](pkg/engine/plan) | per statement: operation, lock mode, touched tables, required invariants and attacks, one-way marker |
| Lint | [`pkg/engine/lint`](pkg/engine/lint) | rules PGA001, PGA006–PGA010, each with a `bad` and `good` fixture |
| Clone | [`pkg/engine/clone`](pkg/engine/clone) | fresh databases from the lab template, owned by the least-privilege rehearse role |
| Probe | [`pkg/engine/probe`](pkg/engine/probe) | 10 ms read and write probes and stall measurement |
| Rehearse | [`pkg/engine/rehearse`](pkg/engine/rehearse) | runs the migration, the attacks and the before/after comparison; collects observations |
| Attacks | [`pkg/engine/attack`](pkg/engine/attack) | ATK-001, 003, 004, 005a, 005b; an optional model adversary can add runs from registered templates, never remove required ones |
| Proof contract | [`schema/`](schema/), [`pkg/proof`](pkg/proof) | JSON Schemas (proof, manifest, observation, plan, envelope) and the code that computes the verdict |
| API and console | [`internal/api`](internal/api), [`web/`](web/), [`api/openapi.json`](api/openapi.json) | REST API (OpenAPI 3.1), change requests, approvals, budgets, audit log; React console |
| MCP server | [`internal/mcp`](internal/mcp) | propose-only tools for coding agents (`lint_migration`, `propose_change`, `rehearse_change`, `get_proof`, …) |
| GitHub Action | [`action/`](action/) | rehearses changed migrations, comments the proof on the PR, uploads SARIF |
| GitLab CI template | [`gitlab/`](gitlab/) | CI/CD component: rehearses changed migrations, Code Quality report, proof as a merge request note |
| Lab | [`lab/`](lab/) | demo template generator, lab roles, previous-version queries for ATK-001, sample workload |
| Agent skill | [`skills/safe-postgres-migrations`](skills/safe-postgres-migrations) | teaches agents the lint → propose → rehearse → fix loop |

**Interfaces, one proof.**
- **GitHub Action**: `uses: pgairlock/pgairlock/action@<sha>`; see [action/README.md](action/README.md).
- **MCP**: `claude mcp add pgairlock -- pgairlock mcp` (Claude Code); other MCP clients run `pgairlock mcp` over stdio.
- **Skill**: `/plugin install safe-postgres-migrations --marketplace pgairlock/pgairlock` in Claude Code, or copy `skills/safe-postgres-migrations/SKILL.md`.

## How it compares

Based on each project's own documentation (linked in the first column), checked 2026-11-30. "–" means not documented or not a goal of the tool.

| | Static lint | Runs the migration on a clone with data | Measures read/write stalls | Attacks (old app, rollback, lock convoy) | Proof bound to inputs | Approval by a non-author; agents cannot approve | Open source |
|---|---|---|---|---|---|---|---|
| **pgairlock** | yes | yes, lab template clone | yes, 10 ms probes vs budgets | yes | yes, manifest + digest | yes | Apache-2.0 |
| [Squawk](https://github.com/sbdchd/squawk) | yes | – | – | – | – | – | Apache-2.0 |
| [Atlas](https://atlasgo.io/lint/analyzers) | yes, 50+ analyzers | [`migrate test`](https://atlasgo.io/testing/migrate) on a dev database with test data (Atlas Pro) | lock profile per statement, preview (Atlas Pro) | – | – | – | Apache-2.0 core; Pro features closed |
| [pgroll](https://github.com/xataio/pgroll) | – | executes on the target database (expand/contract) | – | keeps old and new schema versions working; instant rollback | – | – | Apache-2.0 |
| [Flyway / Redgate](https://documentation.red-gate.com/fd/check-277578869.html) | `check -code` | `check -dryrun` (Teams/Enterprise), `check -changes` (Enterprise) | – | – | – | – | Community edition Apache-2.0; check reports paid |

pgroll and pgairlock solve different steps: pgroll changes how a migration is executed in production; pgairlock produces evidence about a migration before anyone approves it.

## Real-world example

[Three migrations adapted from an open-source e-commerce platform](docs/case-studies/ecommerce-migrations.md), rehearsed before and after fixing them (synthetic data, 1 to 3 million rows):
<!-- proof: docs/case-studies/ecommerce-migrations/proofs/V3.json -->
- A full-table `UPDATE` backfill in one transaction stalled reads and writes for **15.3 s** (ATK-005b: 15,063 ms). No lint rule covered it; the rehearsal measured it.
  <!-- proof: docs/case-studies/ecommerce-migrations/proofs/V1.json docs/case-studies/ecommerce-migrations/proofs/V2.json docs/case-studies/ecommerce-migrations/proofs/V7.json docs/case-studies/ecommerce-migrations/proofs/V10.json -->
- Five columns plus a plain index: **338.651 ms** write stall, red. With `CREATE INDEX CONCURRENTLY` and `lock_timeout = '100ms'` the stall fell to **3.869 ms**, but ATK-003 still broke: after an interrupted build, re-running the file left the index invalid, because `IF NOT EXISTS` skips it. Dropping the index concurrently first made it green (**3.327 ms**). The `'2s'` timeout lint used to suggest broke ATK-005a (2000 ms), which changed the PGA006 fix text in v0.1.1.
  <!-- proof: docs/case-studies/ecommerce-migrations/proofs/V5.json -->
- Renaming `name` to `title` broke a previous-version query (`42703 column "name" does not exist`); fixing the locks did not change that verdict.

## Security model

- **Lab only.** The engine connects only to a lab on `127.0.0.1`/`localhost` (default port 55432) or CI services. Never point it at production.
- **Least privilege.** Migrations run as a rehearse role that owns only its clone; probes get `SELECT (id), UPDATE (id)` on touched tables.
- **Agents propose only.** MCP tools and `agent:propose` tokens cannot approve, reject or apply; untrusted SQL comments cannot change a verdict.

Details and the tests behind each claim: [security-notes.md](security-notes.md). Reporting: [SECURITY.md](SECURITY.md).

## Status and limitations

Early (v0.2.x). **Supported PostgreSQL: 14 to 18.** CI runs the integration suite on each of the five majors; `pgairlock doctor` warns outside that range. A proof is **evidence from this workload on this clone**, not a guarantee about production. Stall budgets are measured on the probe series; a declared `--workload` is recorded in the manifest and replayed synthetically during the performance trial (observations only, not production traffic), and locks come from the plan, not from `pg_locks` during the run. See [v0.2.0 release notes](.github/release-notes/v0.2.0.md#limitations-in-v020) and [v0.1.0 limitations](.github/release-notes/v0.1.0.md#limitations-in-v01).

## Contributing

[CONTRIBUTING.md](CONTRIBUTING.md) for the workflow, [AGENTS.md](AGENTS.md) for the rules, validation commands and task router. Every rule and attack ships with a `bad` and a `good` fixture.

## License

[Apache-2.0](LICENSE)
