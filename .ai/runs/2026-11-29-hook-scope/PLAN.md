# Hook coverage: plan
Issue: #2   Spec: .ai/specs/2026-11-29-delivery-workflow.md (W14, W17)   Branch: test/2-hook-scope

## Agreement (before any code)
- Goal / who benefits: maintainers get executable evidence for hook refusals.
- Scope: test all guarded path categories and Git-hook refusals; broaden the agent guard to the full trees required by issue #2.
- Out of scope: protected fixtures, public contracts, policy/auth, dependencies, network and publishing.
- Success criteria (checkable): exit 2 for nested, new and non-Go paths under both protected trees; pre-commit rejects a synthetic denylisted reference; commit-msg rejects invalid and accepts Conventional messages.
- Sources of truth: user-provided issue #2 criteria, AGENTS.md, CONTRIBUTING.md, delivery workflow W14/W17.
- Proof that will be captured: failing test output before guard changes in the commit message; final test-hooks and check-agents output.

## Phases
- [x] 1. failing tests (RED)
- [x] 2. implementation (GREEN)
- [x] 3. refactor, docs

## Progress
- 2026-11-29: inspected guidance and existing hooks; scope matches the requested work.

- 2026-11-29 RED: test-hooks exited 1; 13 attack-path cases returned 0 instead of 2. Git refusal tests passed.
- 2026-11-29 GREEN: broadened guard path matching to both full trees; test-hooks and check-agents pass.

## Decisions / open questions
- Use only a temporary synthetic denylist; never read the real private pattern file.
- Exercise Git hooks in a disposable repository; no network or push.

## Friction log
- Existing attack implementation test explicitly expected permission contrary to issue #2.
