# Attack oracle guard: plan
Issue: #2, #67   Spec: .ai/specs/2026-11-28-attacks-core.md (Registry), .ai/specs/2026-11-29-delivery-workflow.md (W17)   Branch: test/2-hook-scope

## Agreement (before any code)
- Goal / who benefits: maintainers retain oracle protection while agents can implement attacks.
- Scope: guard path matching, hook tests, AGENTS.md protection rule and router note.
- Out of scope: oracle edits, public contracts, dependencies, policy/auth, push.
- Success criteria (checkable): all regression paths and attack invariant*/testdata/bad.sql/good.sql/doc.md paths refuse with protected gate stderr; implementation, adversary and nested lookalike paths allow; shell commands cover bare regression trees and protected filenames.
- Sources of truth: explicit maintainer decision in this follow-up; attack registry spec.
- Proof that will be captured: RED on unchanged guard, GREEN test-hooks and check-agents output.

## Phases
- [x] 1. failing tests (RED)
- [x] 2. implementation (GREEN)
- [x] 3. refactor, docs

## Progress
- 2026-11-29: scope authorized by maintainer follow-up; inspected specs and existing harness.

- 2026-11-29 RED: unchanged guard failed 18 cases (implementation/lookalike refusals and missed bare regression shell targets).
- 2026-11-29 GREEN: all 77 hook checks passed; check-agents passed (3303/12000 bytes and all router paths).

## Decisions / open questions
- Shell matching is heuristic; cd-relative writes cannot be caught.
- Use synthetic private patterns and disposable Git test repository.

## Friction log
- None.

## Round 2 agreement (before code)
- Scope: directory and glob shell targets, normalized file paths with repository escape refusal, case-insensitive matching; guard and hook tests only.
- Out of scope: protected oracle changes, public contracts, dependencies, push.
- Success criteria: requested write cases refuse; implementation edits and read-only commands remain allowed.
- Proof: RED on unchanged guard, GREEN scripts/test-hooks.sh and scripts/check-agents.sh; one new commit, Refs #2.
- RED: unchanged guard failed 150 checks; scripts/test-hooks.sh exited 1.
- GREEN: all 247 hook checks passed (exit 0); scripts/check-agents.sh passed size 3303/12000 and every router path.
- Retained limitation: shell matching is heuristic, not a shell parser; cd-relative writes remain outside this change.
