# Project update: plan
Issue: #9   Spec: .ai/specs/2026-11-28-authz.md   Branch: fix/9-project-update

## Agreement (before any code)
- Goal / who benefits: team members manage projects safely.
- Scope: verify existing T9.1; versioned rename, audited soft delete, REST documentation and authorization coverage (T9.2/T9.3).
- Out of scope: auth/policy changes, dependencies, protected oracles, push/merge.
- Success criteria: create/list and name errors; rename CAS conflicts; delete refuses non-terminal changes; cross-team 404 and agent 403; audit mutations.
- Sources of truth: user task #9 and authz/approval specs. Requested REST changes are explicitly authorized.
- Proof that will be captured: RED HTTP tests, GREEN lab integration tests, build/vet/unit suite.

## Phases
- [x] 1. failing tests (RED)
- [x] 2. implementation (GREEN)
- [x] 3. refactor, docs

## Progress
- Inspection: T9.1 implementation and regression test already present in baseline.
- RED: TestProject_Rename and TestProject_Delete failed with 404 against old routes; TestProject_CreateAndList passed. Tests committed as 99b0e16.
- GREEN: project CRUD, cross-team, agent and developer route coverage pass; status table checks every change status and retained soft-delete rows.
- Verification: gofmt; go build ./...; go vet ./...; go test ./...; lab go test -tags integration ./internal/api ./internal/store -count=1 all pass.
- Gates: check-private.sh, test-hooks.sh, check-agents.sh and git diff --check pass.
- OpenAPI regenerated and authz contract documented; migration 00005 follows existing maximum 00004.

## Decisions / open questions
- Terminal changes: rejected or deployed; soft-deleted drafts do not block deletion.
- Keep existing name uniqueness constraint, including deleted project names.
- No AI commit attribution per session instruction.

## Friction log
- Sandbox blocked default Go cache writes and local listeners; used a temporary Go cache and approved execution for lab/listener tests.
