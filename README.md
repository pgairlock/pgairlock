# pgairlock

**Agents can propose migrations. Only proof ships.**

pgairlock puts every Postgres schema change through an airlock before it reaches production:

1. **Rehearse** the migration on a clone under a synthetic workload and measure what applications actually feel: read and write stalls per table, lock queues, data before and after.
2. **Attack** it with a catalog of scenarios drawn from real-world migration failures: old application queries, lock convoys behind long transactions, interrupted concurrent index builds, rollbacks.
3. **Prove** it: a Change Proof records numbered observations and invariant verdicts computed by code, plus what was *not* checked.
4. **Approve** on evidence: a DBA approves the exact proof. Any edit invalidates the approval. Authors and agents cannot approve.

> Status: early development (v0.1 in progress). The proof is evidence from a given workload on a given clone, not a guarantee about production.

## Interfaces
- CLI with `--json` output and stable exit codes
- MCP server (propose-only: no approve or apply tools)
- REST API (OpenAPI 3.1) and a web console for change requests and approvals
- GitHub Action with a PR comment and SARIF output

## Quickstart (local demo)
Requires Docker. Everything listens on `127.0.0.1` only.

```
export PGAIRLOCK_SECRET_KEY="$(openssl rand -base64 32)"   # seals stored connection DSNs
export PGAIRLOCK_DEMO_PASSWORD='choose-a-password'          # for the three demo accounts
docker compose up --build
```

Open <http://127.0.0.1:8080/console/> and sign in as `dev@demo.test`, `dba@demo.test` or `dba2@demo.test`. The `init` service seeds a team `demo` with a developer and two DBAs and a project `orders`, using `pgairlock admin` (there is no HTTP admin). Ports are overridable with `PGAIRLOCK_PORT` and `PGAIRLOCK_LAB_PORT`.

The demo serves the API and the console from one origin with a strict Content-Security-Policy. Rehearsals answer `503 engine_unavailable` until the engine adapter is wired into `serve`, so the demo shows sign-in, the change queue and change details, not proofs. The end-to-end path with proofs runs in the integration tests.

Without Docker: `scripts/build-console.sh` builds `bin/pgairlock` with the console embedded; then `pgairlock admin migrate`, seed with `pgairlock admin …`, and `pgairlock serve` (`PGAIRLOCK_DATABASE_URL`, `PGAIRLOCK_SECRET_KEY`; add `--insecure-cookies` for plain HTTP on localhost and `--hsts` only behind TLS).

## Development
See [AGENTS.md](AGENTS.md) for the rules, validation commands and the task router, and [CONTRIBUTING.md](CONTRIBUTING.md) for the workflow.

## License
Apache-2.0
