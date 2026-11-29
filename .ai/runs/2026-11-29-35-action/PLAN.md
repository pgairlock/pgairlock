# Action safety tests: plan
Issue: #35   Spec: .ai/specs/2026-11-29-delivery-workflow.md (W17)   Branch: test/35-action

## Agreement (before any code)
- Goal / who benefits: contributors can detect regressions in proof publication and workflow safety.
- Scope: T35.1 structural action tests; T35.2 parsed workflow/example guard; T35.3 same-repo PR script sequence with fake binaries, wired into existing CI entry points.
- Out of scope: workflow edits (explicit user restriction), dependencies, public contracts, protected oracle changes, database/network calls, push or merge.
- Success criteria (checkable): reject unsafe step order/conditions and softened Decide; reject unsafe workflow triggers/permissions and missing top-level permissions; capture red proof comment before final failure.
- Sources of truth: issue #35 task text, action/action.yml, existing ci.yml action job, delivery-workflow spec W17.
- Proof that will be captured: negative mutations before green validation; action harness, Go build/tests, shellcheck when available.

## Phases
- [x] 1. failing tests (RED)
- [x] 2. implementation (GREEN)
- [x] 3. refactor, docs

## Progress
- Read guidance/spec and existing action/CI scripts; working tree clean on requested branch.

- RED: no-op structural/permission checks accepted eight unsafe cases each; tests failed before validator implementation.
- GREEN: parsed structure and workflow checks pass; e21f1d6 and 421aaee record T35.1/T35.2.
- RED: same-repo PR sequence test failed before harness implementation. GREEN: actual local steps record red exit 1, fake gh captures the exact proof before Decide, and removing the comment is detected.
- Validation: action/test/run-tests.sh, scripts/check-workflows.sh, go build ./..., go vet ./..., go test ./..., scripts/check-private.sh, scripts/check-agents.sh, bash -n and git diff --check passed.
- Environment: Go used a temporary cache; full unit suite required permission for local test listeners. ShellCheck unavailable; existing globstar cases skip under macOS Bash 3. No workflows or protected oracles changed.

## Decisions / open questions
- Existing CI invokes action/test/run-tests.sh and go test ./...; use these instead of editing workflows.
- Reuse the existing YAML module; no new dependencies. Same-repo simulation executes local action scripts, stubbing remote upload services.

## Friction log
- No action-specific spec exists in .ai/specs; issue task text supplies the acceptance criteria.
