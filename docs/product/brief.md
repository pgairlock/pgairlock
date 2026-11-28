# Product brief

## Problem
Schema migrations that pass review and linting still take production down: plain index builds block writes, DDL queues behind long transactions and stalls every query, old application versions break on renamed columns, interrupted concurrent builds leave invalid indexes, and rollbacks fail. More and more migrations are written by coding agents and ORMs, so teams need a way to trust a change they did not write.

## For whom
- Teams without a dedicated DBA, where migrations come from agents and ORMs.
- DBAs and platform teams who approve changes for many product teams.

## What pgairlock does
Rehearses each migration on a clone under a synthetic workload, attacks it with a catalog of failure scenarios, and produces a Change Proof with measured observations and code-computed verdicts. A DBA approves that exact proof; agents can only propose.

## MVP (v0.1)
- Lint rules for the most common locking hazards, with safe alternatives.
- Rehearsal with read and write probes per table; correctness check of data before and after.
- Attacks: lock convoy, blocked writes, old application queries, rollback.
- Change requests with statuses, two roles (developer, DBA), team isolation, approval bound to the proof.
- CLI with JSON output, propose-only MCP server, REST API, web console, GitHub Action with PR comment and SARIF.

## Not doing in v0.1
- Replaying production traffic or reading `pg_stat_statements` (workload is synthetic and declared).
- Masking and subsetting of production data.
- Applying changes to production (apply targets the lab only).
- Databases other than Postgres.

## Product rules
- No approval without a green proof for the current manifest; any edit makes the proof stale.
- The author of a change (or the owner of the agent token) cannot approve it.
- Agent tokens can never approve, apply, or manage tokens, roles or budgets.
- Verdicts are computed from observations; missing observations are never success.
- Users only see projects of their teams.
