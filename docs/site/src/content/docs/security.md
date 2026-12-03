---
title: Security model
description: Trust boundaries of pgairlock in short.
sidebar:
  order: 1
---

## Only the lab
<!-- exit-codes -->
- Rehearsals and attacks run only on clones of a prepared lab template. Before connecting, the DSN is checked: maintenance database `postgres`, host `127.0.0.1` or `localhost`, the lab port, and the same for every fallback host. Anything else is refused (exit code 4).
- A source that is not a template database is refused; pgairlock never terminates sessions on a source database.
- Attack helper sessions use a least-privilege database role.

## Agents propose, people approve
- The MCP server (local mode: stdio, or streamable HTTP on a loopback address with a bearer token; server mode: `POST /mcp` on `pgairlock serve`, `agent:propose` tokens only) has no approve, apply, token, role or budget tool, and local mode has no approval at all. REST agent tokens are bound to one project and to the `agent:propose` scope and cannot approve.
- There is no automated fix loop: after a red or amber proof an agent may change the migration and propose it again, which is a new change request with its own rehearsal and proof.
- A DBA approves the exact proof (digest, manifest, target environment, expected schema). The author of a change, or the owner of the token that proposed it, cannot approve it. Any edit makes the proof and approval stale.
- Teams, users and roles are managed only by the local `pgairlock admin` command; there is no admin HTTP API.

## Evidence, not opinion
- Verdicts are computed by code from numbered observations. Missing or failed observations never count as success.
- Model output (adversary parameters, notes) is validated as strict JSON, may only cite existing observations, and never sets a verdict or status. Only schema DDL, migration SQL and the scenario catalog are sent to models, never row data or connection strings.
- Text from migrations and proofs is treated as data: it is escaped in pull request comments and the console.

## Supply chain
- Release archives come with `checksums.txt`, SBOMs and build provenance attestations; the container image is distroless and runs as a non-root user.
- The GitHub Action pins third-party actions by commit SHA, passes inputs through environment variables, and runs on `pull_request` with minimal permissions.

What each claim is verified by, and what is not yet verified, is listed in `security-notes.md` in the repository.

Report vulnerabilities as described in `SECURITY.md` in the repository.
