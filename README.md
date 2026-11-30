# pgairlock

**Agents can propose migrations. Only proof ships.**

## The problem
A migration that is fine on a small development database can stall production. A plain `CREATE INDEX` on a large table blocks writes for the whole build; an `ALTER TABLE` waiting behind a long transaction blocks the reads queued behind it. More migrations are now written by AI agents, and the reviewer usually sees only a SQL diff.

## The idea
See what the migration really does before approving it, and approve that evidence.

## How it works
1. pgairlock makes a fresh clone of a lab template database (2,000,000 rows by default, or your own schema and data).
2. It runs the migration while probes read and write the touched tables every 10 ms, and measures the stalls against per-table budgets (200 ms by default).
3. It attacks the migration with a catalog of scenarios: a lock convoy behind a long reader, writes during an index build, an interrupted `CREATE INDEX CONCURRENTLY` and its repair, a rollback with the undo file, and queries of the previous application version.
4. It compares row counts and table checksums before and after.
5. It writes a Change Proof: numbered observations, invariant verdicts computed by code, and a list of what was not checked. The verdict is green, amber (incomplete evidence) or red. A model may add notes that cite observation IDs; it never decides the verdict.
6. A DBA who is not the author approves that exact proof. Editing the SQL makes the proof stale and invalidates the approval. Agents can propose and rehearse changes but never approve.

## What it catches
- **Lock stalls**: a plain `CREATE INDEX` blocking writes for the whole build ([ATK-005b](pkg/engine/attack/atk005b/doc.md)); an `ALTER TABLE` without a short `lock_timeout` queuing behind a long reader and blocking every read behind it ([ATK-005a](pkg/engine/attack/atk005a/doc.md)); `ADD FOREIGN KEY`, whose plan covers both the table and the referenced table.
- **Breaking the previous application version**: renaming or dropping a column an old query uses, or a new `NOT NULL` column an old `INSERT` omits ([ATK-001](pkg/engine/attack/atk001/doc.md), run against the previous-version queries in [lab/queries/v1](lab/queries/v1)).
- **Data changes**: row counts and table checksums before and after; an undeclared `DELETE` or `UPDATE` breaks `rows_preserved` or `data_preserved` (red). A change request can declare a `row_count_delta` or a `column_changed` backfill; the declaration is checked, and what it leaves uncompared is listed as not checked.
- **Irreversible changes**: the undo file must restore the schema and the data ([ATK-004](pkg/engine/attack/atk004/doc.md)).
- **Interrupted concurrent index builds**: a cancelled `CREATE INDEX CONCURRENTLY` must leave no invalid index after repair ([ATK-003](pkg/engine/attack/atk003/doc.md)).
- **Lint before rehearsal**: rules PGA001 and PGA006–PGA010 ([pkg/engine/lint/rules](pkg/engine/lint/rules)) flag index builds without `CONCURRENTLY`, a missing `lock_timeout`, `CONCURRENTLY` inside a transaction, drops, renames and drop-and-add pairs, with a `fix:` line giving the safe alternative where there is one. Lint findings never decide the verdict.

> Status: early development (v0.1 in progress). The proof is evidence from a given workload on a given clone, not a guarantee about production.

![pgairlock: a plain CREATE INDEX rehearses red, the concurrent build rehearses green](docs/assets/demo.gif)

*Recorded 2026-11-28 with `docs/demo/record.sh` on a local lab: Postgres 17, `customer_interactions` with 5,000,000 rows (50,000 customers, seed 42), synthetic workload, 200 ms write-stall budget. Plain `CREATE INDEX`: measured write stall 738.677 ms in the performance trial and 778.779 ms during the ATK-005b attack's 774 ms build window, so the proof is red. `CREATE INDEX CONCURRENTLY` in a no-transaction file: write stall 2.473 ms, ATK-003 interrupt-and-repair held with 0 invalid indexes, so the proof is green. Evidence from this workload on this clone. [MP4](docs/assets/demo.mp4)*

## How it looks

The web console is where developers propose changes and DBAs decide on them. The images below come from a local `pgairlock serve` with the real rehearsal engine: lab template with 5,000,000 rows in `customer_interactions`, default 200 ms stall budgets, team `demo` with a developer and two DBAs.

### Propose, lint, rehearse

![A developer creates a change request with a plain CREATE INDEX, sees two lint findings, rehearses it and gets a red proof](docs/assets/console/propose-lint-rehearse.gif)

*A developer pastes a plain `CREATE INDEX`, gets lint findings PGA001 and PGA006, rehearses on a clone and lands on a red proof (the wait for the rehearsal, about 19 s, is cut).*

![Change queue listing change requests with red, amber and green verdicts and their statuses](docs/assets/console/change-queue.png)

*The change queue: change requests of the viewer's teams with verdict and status.*

### Read the proof

![Red proof of CR-2: write stall 849 ms against a 200 ms budget, ATK-005b broke, decision panel says approval is not possible](docs/assets/console/proof-red.png)

*Red: the plain index build stalled writes for 849 ms against a 200 ms budget and attack ATK-005b broke. Each reason links to its observation.*

![Amber proof of CR-3: one statement is not modeled by the plan, so the evidence is incomplete](docs/assets/console/proof-amber.png)

*Amber: `COMMENT ON COLUMN` is outside the plan's model, so the evidence is incomplete and approval needs an exception with a reason.*

![Green proof of CR-1: all four required invariants and one required attack held, write stall 18 ms](docs/assets/console/proof-green.png)

*Green: `CREATE INDEX CONCURRENTLY` with a `lock_timeout`; all required invariants and attacks held.*

![Red proof of CR-8: renaming customers.name breaks old_app_queries_ok, ATK-001 broke](docs/assets/console/proof-red-old-query.png)

*Red for a different reason: renaming `customers.name` breaks a previous-version query (`ATK-001`), although the lock stalls stayed within budget.*

![Attack cards of CR-8: ATK-001 broke with 42703 column "name" does not exist, ATK-004 inconclusive without an undo file, ATK-005a held](docs/assets/console/proof-red-old-query-attacks.png)

*Each attack reports what it tried, what it expected and what it got; without an undo file the rollback attack is inconclusive.*

<details>
<summary>Full proof page: plan, invariants, attacks, warnings, not checked, observations</summary>

![Full red proof page with the plan, invariants table, ATK-005b attack card with tried, expected and got, warnings, not-checked list and all 25 observations](docs/assets/console/proof-red-full.png)

*Every section of a proof. "Not checked" and warnings are always shown and never change the verdict.*

</details>

### Decide

![DBA dba@demo.test approves CR-1: types the change id and confirms, the change becomes Approved](docs/assets/console/dba-approve.gif)

*A DBA approves a green proof: the confirmation shows the proof digest, manifest and target environment, and requires typing the change id.*

![Approval confirmation for CR-1 listing version, verdict, proof digest, manifest sha and the staging environment](docs/assets/console/approve-confirm.png)

*The approval binds to this exact content. Any edit to the change makes it stale.*

![CR-6 authored by a DBA: Approve is disabled with the reason "You authored this change. Another DBA must approve it."](docs/assets/console/author-cannot-approve.png)

*Authors cannot approve their own change, even as a DBA; disabled actions always say why.*

### Teams and budgets

![A DBA of another team opens CR-1 and gets "Change request not found"](docs/assets/console/team-isolation.png)

*A DBA of another team gets "not found" for a change outside their teams.*

![Lock budgets of the billing project: read stall 300 ms and write stall 500 ms on public.customers, with a form to set another budget](docs/assets/console/budgets.png)

*Per-project lock budgets (DBA only). Changing one makes the project's existing proofs stale.*

<details>
<summary>More: sign-in, an approved change, dark theme</summary>

![Sign-in form with email and password](docs/assets/console/sign-in.png)

![CR-4 approved: green proof, status Approved, decision actions disabled with "Nothing to decide"](docs/assets/console/approved.png)

![Red proof of CR-2 in the dark theme](docs/assets/console/proof-red-dark.png)

</details>

## Quickstart

### Rehearse a migration (CLI)
From a clone of this repository (Go 1.27+ and Docker). The demo migrations below are in `docs/demo/`; a release binary from the releases page works too:

```sh
go build -o bin/pgairlock ./cmd/pgairlock && export PATH="$PWD/bin:$PATH"

# 1. The lab: a local Postgres only pgairlock talks to (127.0.0.1:55432 is the default lab port).
docker run -d --name pgairlock-lab -p 127.0.0.1:55432:5432 -e POSTGRES_PASSWORD=lab postgres:17
until docker exec pgairlock-lab pg_isready -U postgres; do sleep 1; done

# 2. Demo template (2,000,000 rows) and the least-privilege lab roles (~/.config/pgairlock/lab.json).
pgairlock lab init

# 3. Lint, rehearse and read the proof of the naive migration from the demo.
pgairlock lint docs/demo/V7__customer_idx.sql
pgairlock rehearse --file docs/demo/V7__customer_idx.sql --out proof.json
pgairlock prove --proof proof.json --format md

# 4. The fixed migration rehearses green.
pgairlock rehearse --file docs/demo/V8__customer_idx.sql --out green.json
```

`lint`, `rehearse` and `prove` exit with the verdict (0 green, 1 red or findings, 3 amber), so a red proof exits 1 even though the command worked. Stall values depend on the machine and the table size: on the default 2M-row template a plain index build is usually a few hundred ms (red against 200 ms); the recording above used 5M rows.

If port 55432 is taken, start the lab on another port and tell pgairlock: `export PGAIRLOCK_LAB_PORT=55433 PGAIRLOCK_LAB_DSN='postgres://postgres:lab@127.0.0.1:55433/postgres?sslmode=disable'`.

### Your own schema
Load your schema and representative (never production) data into a database on the lab, then make it a template and pass `--template`:

```sh
psql "postgres://postgres:lab@127.0.0.1:55432/postgres" -c 'CREATE DATABASE myapp_tpl'
psql "postgres://postgres:lab@127.0.0.1:55432/myapp_tpl" -f schema-and-fixtures.sql
# every table a migration touches needs a sentinel row with primary key id = 0 (fill required columns too):
# the read and write probes use it
psql "postgres://postgres:lab@127.0.0.1:55432/myapp_tpl" -c "INSERT INTO orders (id, note) VALUES (0, 'sentinel')"
psql "postgres://postgres:lab@127.0.0.1:55432/postgres" -c 'ALTER DATABASE myapp_tpl IS_TEMPLATE true ALLOW_CONNECTIONS false'
pgairlock rehearse --template myapp_tpl --file migrations/V2__add_status.sql --out proof.json
```

`pgairlock lab init` must have run once on the lab: it creates the lab roles that migrations run as (they never run as the admin).

## Console demo (docker compose)
The web console for change requests and approvals. Requires Docker; everything listens on `127.0.0.1` only. The compose file starts its own lab on port 55432: stop the `pgairlock-lab` container from the CLI steps first, or set `PGAIRLOCK_LAB_PORT`.

```
export PGAIRLOCK_SECRET_KEY="$(openssl rand -base64 32)"   # seals stored connection DSNs
export PGAIRLOCK_DEMO_PASSWORD='choose-a-password'          # for the three demo accounts
docker compose up --build
```

Open <http://127.0.0.1:8080/console/> and sign in as `dev@demo.test`, `dba@demo.test` or `dba2@demo.test`. The `init` service runs `pgairlock lab init` on the compose lab (template `pgairlock_golden` and the least-privilege lab roles; the role passwords go to a named volume shared with `pgairlock`), then seeds a team `demo` with a developer and two DBAs and a project `orders`, using `pgairlock admin` (there is no HTTP admin). Ports are overridable with `PGAIRLOCK_PORT` and `PGAIRLOCK_LAB_PORT`.

Rehearsals run on the compose lab: a change proposed on `orders` (tables of the `pgairlock_golden` template, such as `customers`) is linted and rehearsed on a clone and gets a real Change Proof. Approval needs an environment in the project, which a DBA adds in the console; there is no admin command for it. The lab tools only connect to `127.0.0.1`, so `init` and `pgairlock` share the network namespace of the `lab` service. `docker compose down -v` removes the lab, the lab config and the console state together.

The demo serves the API and the console from one origin with a strict Content-Security-Policy.

Without Docker: `scripts/build-console.sh` builds `bin/pgairlock` with the console embedded; then `pgairlock admin migrate`, seed with `pgairlock admin …`, and `pgairlock serve` (`PGAIRLOCK_DATABASE_URL`, `PGAIRLOCK_SECRET_KEY`; add `--insecure-cookies` for plain HTTP on localhost and `--hsts` only behind TLS).

## Interfaces
Three entry points, one proof:
- **CLI**: `lint`, `plan`, `rehearse`, `prove`, `diff`; every command takes `--json` (shared envelope) and exits 0 green, 1 red or findings, 2 usage, 3 amber, 4 refused, 5 environment. `lint` prints a `fix:` line with the safe alternative under findings that have one; `diff OLD.sql NEW.sql` derives the DDL between two schema dumps and runs it through plan and lint.
- **GitHub Action**: `uses: pgairlock/pgairlock/action@<sha>` rehearses the changed migration on a Postgres service, comments the proof on the pull request and uploads SARIF. It takes the binary from `binary-path` (built or installed earlier in the job, for example for `pgairlock lab init`) or downloads the release given as `version` (for example `v0.1.1`) and verifies it against the release `checksums.txt` (see [action/README.md](action/README.md)).
- **MCP**: `pgairlock mcp` gives coding agents propose-only tools (`lint_migration`, `propose_change`, `rehearse_change`, `get_proof`, …). Claude Code: `claude mcp add pgairlock -- pgairlock mcp` (add `-e PGAIRLOCK_TEMPLATE=myapp_tpl` and the lab variables above if you changed them).

The REST API (OpenAPI 3.1, [api/openapi.json](api/openapi.json)) and the web console serve change requests and approvals. MCP has no approve or apply tools.

## Real-world example
[docs/case-studies/ecommerce-migrations.md](docs/case-studies/ecommerce-migrations.md): rehearsing real migrations adapted from an open-source e-commerce platform: a plain index, a full-table backfill and a column rename, before and after fixing them.

## Limitations
What v0.1 does not check, and statements that make a proof amber: see [Limitations in v0.1](.github/release-notes/v0.1.0.md#limitations-in-v01).

Since v0.1.0, a declared workload (`pgairlock rehearse --workload lab/workload.yaml`, or `PGAIRLOCK_WORKLOAD` for `serve`) is recorded in the manifest and the performance trial (`workload_sha`, seed, offered QPS, concurrency, mix): a different workload file gives a different `manifest_sha`. It is still not replayed: the measured traffic is the 10 ms read and write probes, and the proof's `not_checked` says so.

## Install
- Binaries for Linux, macOS and Windows (amd64, arm64) with `checksums.txt` on the releases page.
- Container image: `docker run --rm ghcr.io/pgairlock/pgairlock:<version> --help` (distroless, non-root).

## Agent skill
The `safe-postgres-migrations` skill teaches coding agents the MCP tools and the workflow they drive themselves: lint, propose, rehearse, read the proof, and on red or amber change the migration and propose again (pgairlock has no automated fix loop). In Claude Code:

    /plugin install safe-postgres-migrations --marketplace pgairlock/pgairlock

Other agents: copy `skills/safe-postgres-migrations/SKILL.md` into their skills directory.

## Development
See [AGENTS.md](AGENTS.md) for the rules, validation commands and the task router, and [CONTRIBUTING.md](CONTRIBUTING.md) for the workflow.

## License
Apache-2.0
