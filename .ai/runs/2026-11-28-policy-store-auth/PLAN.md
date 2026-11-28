# policy-store-auth: plan
Issue: #13, #14, #29 (approval), #6, #7, #8, #39 (authz)   Spec: `.ai/specs/2026-11-28-approval.md`, `.ai/specs/2026-11-28-authz.md` (branch `spec/core-specs`, review round 1 applied)   Branch: `feat/policy-store` (PR A), `feat/policy-store-auth` (PR B), stacked on `feat/proof-contract`

## Agreement (before any code)
- Goal / who benefits: a DBA's approval can only bind to the exact green proof, manifest, environment and from-schema of the current change, and agents can never approve. Every adapter (REST, console, CLI, MCP) gets this from one place.
- Scope:
  - PR A: `internal/policy` (state machine, R01–R07, precedence, binding, freshness, idempotency as pure functions); `internal/store` (pgx/v5, embedded goose migrations for contract §9 tables, transactional enforcement of the approval spec, manifest-input revision lock, append-only audit log); envelope exit code 4 for policy refusals.
  - PR B: `internal/auth` (argon2id, sessions, API tokens, `Authorize(principal, route, resource)` scope matrix); `pgairlock admin` (cobra) writing the audit log.
- Out of scope: REST/huma routes and middleware wiring (`internal/api`), the console, MCP, the engine (lint/rehearse produce proofs elsewhere), apply/deploy (P2).
- Success criteria (checkable): the unit and integration tests named in the specs' test plans pass where their layer exists in this PR; RED shown first; `go test ./...` and `go test -tags integration ./...` against Postgres 17 pass.
- Sources of truth: the two specs, review round 1, contract §9.
- Proof that will be captured: test names and results, RED commits, deliberate-break checks in the PR evidence cards.

## Phases
- [x] 1. policy RED → GREEN (ab5d9c1, 3172b6c)
- [x] 2. store RED → GREEN (d5c63ac, 5403a20)
- [x] 3. auth RED → GREEN (443517c, a4becc9; deliberate break: skipping visibility fails the IDOR tests)
- [x] 4. admin CLI RED → GREEN (2609146, ceecd43)

## Decisions / open questions
1. Spec tests named for `internal/api` (`TestApprove_Path`, `_ProofChanged`, `_Concurrent`, `_Idempotent`) are implemented at the store layer, where the transaction lives; the API layer does not exist yet.
2. The approval takes the project row FOR SHARE right after the policy checks and before reading the proof; it does not lock the change row, so two concurrent approvals reach the compare-and-swap and the loser gets `proof_changed` (P-AC10). A budget update committed first yields `proof_stale` (or `invalid_transition` if the approval started later).
3. Binding and freshness checks follow the precedence list (environment, from-schema, then proof_stale, then proof_changed). Reject binds to `expected_version` only and skips binding and freshness checks.
4. Manifest recomputation = recorded manifest with the store-held inputs (files, budget values of the recorded invariants) and an engine overlay (engine/registry inputs) applied.
5. Refusals are committed together with their audit entry and idempotency record; refusals are replayed for the same key and body. `not_found` is not audited (nothing to attach it to without revealing existence).
6. Audit log append-only via triggers (any role, incl. owner) plus REVOKE from PUBLIC; the spec's "application role" is not created by migrations.
7. DSNs are sealed with AES-256-GCM; reads return `dsn_masked`, computed at write time.
8. Exit codes: every policy code → 4 except `not_found`, which keeps 2.
10. `Authorize` order follows the task brief: routes without a resource (admin, unknown) first, then visibility, then the agent allowlist, then role. The spec's pipeline runs the token scope check before visibility; the two differ only for an agent token calling a forbidden action on a foreign or missing resource (404 here, 403 in the spec's order).
11. `admin project create` added: `token create --project` needs a project and there is no HTTP layer yet.
9. Admin commands: the task names `admin member add --role`; the authz spec names `admin role grant|revoke`. Both are provided (`role grant|revoke` alias `member add|remove`).

## Friction log
- Worktree isolation rejects shell lines that combine several commands with git; split into single commands.
