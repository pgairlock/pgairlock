# api: plan
Issue: #6, #7, #13, #14 (REST surface of the approval and authz specs)   Spec: `.ai/specs/2026-11-28-approval.md`, `.ai/specs/2026-11-28-authz.md`   Branch: `feat/api` (stacked on `feat/policy-store-auth`)

## Agreement (before any code)
- Goal / who benefits: the console, CLI and agents reach the approval flow through one authorized REST surface; the end-to-end path test is the submission gate.
- Scope: `internal/app` use cases with an `Engine` port, fake engine (schema example proofs) and an unavailable engine; `internal/api` (huma v2.41 on chi, OpenAPI 3.1 committed in `api/openapi.json`); session/bearer authentication, CSRF for cookie sessions, request id, envelope for every response; `pgairlock serve`.
- Out of scope: the real engine adapter (engine track), MCP Backend (MCP track; TODO in `internal/app`), the console UI, apply (P2).
- Success criteria: `TestPath_LoginChangeRehearseProofApprove`, `TestIDOR_CrossTeam` (positive controls both teams), `TestIDOR_RouteCoverage`, `TestNoHTTPAdminRoutes`, agent-token and developer 403/404 tests, CSRF and 401 tests, `TestOpenAPI_NoDrift`, serve tests: all green against Postgres 17.
- Sources of truth: the two specs and review round 1.
- Proof that will be captured: test names and results, RED commit, deliberate break.

## Phases
- [x] 1. HTTP tests RED (52f3849)
- [x] 2. app + api + serve GREEN
- [x] 3. OpenAPI committed, docs

## Decisions / open questions
1. Engine port is `Manifest(ctx, change)` + `Rehearse(ctx, change, manifest)`, not `Rehearse(ctx, change)`: the store must know the manifest the proof was built under (R04), and it overlays the files and budgets it holds before the engine runs.
2. `serve` uses `UnavailableEngine` (503 `engine_unavailable`) until the engine adapter lands; it never serves fake proofs.
3. CSRF: `X-CSRF-Token` = base64url(SHA-256("pgairlock-csrf:" + session value)), returned by login and `/me`; required on unsafe methods for cookie sessions; bearer tokens are exempt. Cookies are `SameSite=Strict`.
4. Unknown routes: agents → 403 `scope_denied`, humans → 404 (authz step 2); unauthenticated → 401 first.
5. Decisions delegate fully to `store.Decide` (it checks visibility, scope, role and author in the spec's precedence), so they are not double-authorized or double-audited.
6. `POST /projects` by a token principal is refused (agent 403, human token 404): a new project is outside every token's project.
7. Every 404 body is identical (`not_found`, "not found"); huma validation errors are `invalid_input` envelopes; the `$schema` link transformer and docs/schemas endpoints are disabled so bodies are exactly the envelope.
8. `serve --web-dir` serves `web/dist` when given; no build tag needed.
