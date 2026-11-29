# pgairlock

**Agents can propose migrations. Only proof ships.**

pgairlock puts every Postgres schema change through an airlock before it reaches production:

1. **Rehearse** the migration on a clone under a synthetic workload and measure what applications actually feel: read and write stalls per table, lock queues, data before and after.
2. **Attack** it with a catalog of scenarios drawn from real-world migration failures: old application queries, lock convoys behind long transactions, interrupted concurrent index builds, rollbacks.
3. **Prove** it: a Change Proof records numbered observations and invariant verdicts computed by code, plus what was *not* checked.
4. **Approve** on evidence: a DBA approves the exact proof. Any edit invalidates the approval. Authors and agents cannot approve.

> Status: early development (v0.1 in progress). The proof is evidence from a given workload on a given clone, not a guarantee about production.

## Quickstart

![pgairlock: a plain CREATE INDEX rehearses red, the concurrent build rehearses green](docs/assets/demo.gif)

*Recorded 2026-11-28 with `docs/demo/record.sh` on a local lab: Postgres 17, `customer_interactions` with 5,000,000 rows (50,000 customers, seed 42), synthetic workload, 200 ms write-stall budget. Plain `CREATE INDEX`: measured write stall 738.677 ms in the performance trial and 778.779 ms during the ATK-005b attack's 774 ms build window, so the proof is red. `CREATE INDEX CONCURRENTLY` in a no-transaction file: write stall 2.473 ms, ATK-003 interrupt-and-repair held with 0 invalid indexes, so the proof is green. Evidence from this workload on this clone. [MP4](docs/assets/demo.mp4)*

### Rehearse a migration (CLI)
From a clone of this repository (Go 1.27+ and Docker; there is no published release yet):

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

### Console demo (docker compose)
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

### Entry points
Three entry points, one proof:
- **CLI**: `lint`, `plan`, `rehearse`, `prove`; every command takes `--json` (shared envelope) and exits 0 green, 1 red or findings, 2 usage, 3 amber, 4 refused, 5 environment.
- **GitHub Action**: `uses: pgairlock/pgairlock/action@<sha>` rehearses the changed migration on a Postgres service, comments the proof on the pull request and uploads SARIF. Until the first release, build the binary in the job and pass `binary-path` (see [action/README.md](action/README.md)).
- **MCP**: `pgairlock mcp` gives coding agents propose-only tools (`lint_migration`, `propose_change`, `rehearse_change`, `get_proof`, …). Claude Code: `claude mcp add pgairlock -- pgairlock mcp` (add `-e PGAIRLOCK_TEMPLATE=myapp_tpl` and the lab variables above if you changed them).

## Interfaces
- CLI with `--json` output and stable exit codes
- MCP server (propose-only: no approve or apply tools)
- REST API (OpenAPI 3.1) and a web console for change requests and approvals
- GitHub Action with a PR comment and SARIF output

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
