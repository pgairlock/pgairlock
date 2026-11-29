# Product refusal envelopes: plan
Issue: #32   Spec: .ai/specs/issue-map.md (E07-S01), .ai/specs/2026-11-28-rehearsal.md   Branch: fix/32-refusal-envelope

## Agreement (before any code)
- Goal / who benefits: CLI consumers reliably receive actionable, schema-valid refusals.
- Scope: T32.1 strict single-envelope validation and refusal assertions; T32.3 CLI exit 5 against a closed loopback lab port; fixes exposed by these tests.
- Out of scope: admin, serve, MCP; new flags or dependencies; schema, auth and policy changes; publishing.
- Success criteria (checkable): JSON stdout is exactly one schema-valid envelope; usage, policy and environment refusals carry the expected code and nonblank next_action; exits remain 2, 4 and 5.
- Sources of truth: issue #32 task requirements and maintainer scope decision; schema/envelope.v1.json; existing CLI and envelope implementations.
- Proof that will be captured: focused RED before implementation, GREEN after fixes, go build ./..., go vet ./..., go test ./..., repository checks; one commit with RED evidence and Refs #32.

## Phases
- [x] 1. failing tests (RED)
- [x] 2. implementation (GREEN)
- [x] 3. refactor, docs

## Progress
- Read repository guidance, mapped issue #32 to the CLI envelope contract, and inspected existing refusal paths.

- RED: focused CLI tests failed on five usage cases: lint invalid format was ignored with --json; lint/plan missing arguments, lint unknown flag and rehearse extra argument emitted no envelope. Policy and closed-port environment tests passed before implementation.
- GREEN: focused refusal tests passed after routing Cobra usage errors through emit and validating lint format before its JSON override.
- Verification: go build ./..., go vet ./..., go test ./... passed; full CLI package completed in 9.503s. Used a temporary GOCACHE and local-listener permissions for tests.

## Decisions / open questions
- The environment test uses a temporary loopback port as the lab port, closes its listener, and bounds connection time; it needs no database service.
- Preserve text-mode usage coverage while asserting JSON-mode refusals.

## Friction log
- No separate E07-S01 spec exists; issue requirements and the checked-in envelope schema define this change.
