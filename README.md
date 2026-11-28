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

## Install
- Binaries for Linux, macOS and Windows (amd64, arm64) with `checksums.txt` on the releases page.
- Container image: `docker run --rm ghcr.io/pgairlock/pgairlock:<version> --help` (distroless, non-root).

## Agent skill
The `safe-postgres-migrations` skill teaches coding agents the lint → rehearse → fix loop and the MCP tools. In Claude Code:

    /plugin install safe-postgres-migrations --marketplace pgairlock/pgairlock

Other agents: copy `skills/safe-postgres-migrations/SKILL.md` into their skills directory.

## Development
See [AGENTS.md](AGENTS.md) for the rules, validation commands and the task router, and [CONTRIBUTING.md](CONTRIBUTING.md) for the workflow.

## License
Apache-2.0
