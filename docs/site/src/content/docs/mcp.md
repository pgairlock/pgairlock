---
title: MCP for coding agents
description: Connect Claude Code, Codex or Cursor to the propose-only pgairlock MCP server.
sidebar:
  order: 2
---

<!-- output: pgairlock mcp tools/list -->
`pgairlock mcp` serves eight tools over stdio: `describe_schema`, `lint_migration`, `propose_change`, `rehearse_change`, `get_proof`, `list_changes`, `list_rules`, `list_attacks`. There is no approve, apply, token, role or budget tool. In local mode, change requests are stored in `.pgairlock/changes/` and rehearsals run on the local lab (set `PGAIRLOCK_LAB_DSN` and `PGAIRLOCK_TEMPLATE`). Every result is an envelope with `next_action` and `recovery`, so the agent knows what to do next.

## Claude Code

```sh
claude mcp add pgairlock -- pgairlock mcp
```

The `safe-postgres-migrations` skill teaches the workflow:

```text
/plugin install safe-postgres-migrations --marketplace pgairlock/pgairlock
```

## Codex

```toml
# ~/.codex/config.toml
[mcp_servers.pgairlock]
command = "pgairlock"
args = ["mcp"]
```

## Cursor

```json
// .cursor/mcp.json
{
  "mcpServers": {
    "pgairlock": { "command": "pgairlock", "args": ["mcp"] }
  }
}
```

## Streamable HTTP

```sh
export PGAIRLOCK_MCP_TOKEN="$(openssl rand -hex 24)"
pgairlock mcp --http 127.0.0.1:7878
```

The HTTP mode listens on loopback only and requires `Authorization: Bearer $PGAIRLOCK_MCP_TOKEN` on every request.

## Workflow for agents

1. `describe_schema` (DDL only, never rows).
2. `lint_migration` and fix findings.
3. `propose_change` with the forward file and, if possible, the undo file.
4. `rehearse_change`.
5. `get_proof`: on red or amber, follow `recovery`, change the migration, propose and rehearse again.
6. Stop at green: a DBA decides in the console.

See the generated [MCP tool reference](/pgairlock/reference/mcp/).
