# mcp-server-backend: plan
Issue: #33 (T33.1, T33.2)   Spec: .ai/specs/2026-11-28-authz.md (scope matrix: MCP tools map to the agent row)   Branch: feat/33-mcp-server-backend

## Agreement (before any code)
- Goal / who benefits: an agent in any MCP client proposes and rehearses changes against `pgairlock serve` with an `agent:propose` token, scoped to the token's project, and cannot approve.
- Scope: `mcp.Backend` on the app (`internal/app/mcp_backend.go`) over the existing use cases; `POST /mcp` on the REST router behind the REST authentication, admitting only `agent:propose` tokens.
- Out of scope: run and concurrency limits per token (T33.3); local-backend project check (T33.4); `describe_schema` in the real engine adapter (the backend asks the engine through an optional `SchemaEngine` port; until the adapter implements it the tool answers `environment`).
- Success criteria (checkable): `go test -tags integration -run TestMCP_ ./internal/api` passes; dropping the agent-scope check or the change authorization makes it fail.
- Sources of truth: authz spec scope matrix and pipeline; issue #33 gap analysis; `mcp.Authenticator` contract (must refuse tokens without `agent:propose`).
- Proof that will be captured: RED (test does not compile without the route; mutations below fail), GREEN run.

## Phases
- [x] 1. failing tests (RED): `undefined: MCPPath` before the route; mutation "admit any token" → human token opens a session (200); mutation "read the proof without authorization" → foreign get_proof ok=true
- [x] 2. implementation (GREEN)
- [x] 3. refactor, docs (security-notes MCP rows)

## Decisions / open questions
- Every tool call re-reads the token by id (scope, expiry, revocation, owner, project), so the MCP principal strings cannot grant more than the live token.
- `rehearse_change` on a draft or stale change runs the lint step first (the status machine requires `linted` before `rehearse`).
- Lint findings in server mode carry the statement number in the message (the engine port reports statements, not lines); `line` is 0.
- A 401 on `/mcp` is the MCP handler's body (`{"error":"unauthorized"}`), as in local `--http` mode.

## Friction log
- `POST /mcp` is outside the OpenAPI document; the route-table test lists it as a non-API route.
