# CLI envelope: plan
Issue: #32   Spec: .ai/specs/issue-map.md (E07-S01), maintainer scope in task   Branch: fix/32-cli-envelope

## Agreement (before any code)
- Goal / who benefits: CLI consumers receive a schema-valid usage envelope even when flag parsing stops before --json.
- Scope: existing product-command JSON flags and argument/flag errors; retain strict refusal and closed-port tests already present for T32.1/T32.3.
- Out of scope: new flags, non-product envelopes, schema changes, MCP protocol changes, protected fixtures, database access beyond a closed localhost port.
- Success criteria (checkable): product usage errors exit 2 with one valid envelope, error.code=usage and non-empty next_action regardless of flag ordering; version/lab/admin/serve still reject --json.
- Sources of truth: maintainer decision, schema/envelope.v1.json, existing command flags.
- Proof that will be captured: failing regression tests before implementation; focused tests; gofmt, build, vet, full unit suite and repository gates.

## Phases
- [x] 1. failing tests (RED)
- [x] 2. implementation (GREEN)
- [x] 3. refactor, docs

## Progress
- Inspection: T32.1 and T32.3 assertions already exist in the base branch. Cobra usage handling only sees flags parsed before an error.

- RED: new tests failed on old code for all five product commands with --unknown before --json, invalid --lab-port before --json, and a later --json=false.
- GREEN: gofmt, go build ./..., go vet ./..., go test ./... passed; the full suite includes schema/refusal checks and the closed-port exit-5 test.
- Repository gates: check-private.sh, test-hooks.sh and check-agents.sh passed.

## Decisions / open questions
- Follow the maintainer's product-only scope; no persistent root flag or JSON flags for version/lab/admin/serve.

## Friction log
- No dedicated E07-S01 spec file exists; issue-map and the explicit task supply scope.
- Sandbox required a temporary Go build cache and elevated localhost socket access for the full suite.
