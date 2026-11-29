# Lint rule versions: plan
Issue: #20 (T20.2)   Spec: .ai/specs/2026-11-28-rehearsal.md   Branch: fix/20-lint-rule-versions

## Agreement (before any code)
- Goal / who benefits: bind proof freshness to the lint rule versions used by the engine.
- Scope: add lint.Rule.Version, version each registered rule, populate buildManifest Rules, unit regression coverage.
- Out of scope: change classification (T20.1), approval policy, new rules or dependencies, database work.
- Success criteria (checkable): manifest rules are non-empty, sorted, match the registry, and a version-only bump changes the manifest SHA.
- Sources of truth: task T20.2 in issue #20; rehearsal spec; approval spec freshness requirements; schema/manifest.v1.json.
- Proof that will be captured: failing regression output in commit message; passing targeted test, build, vet, full unit suite and repository gates.

## Phases
- [x] 1. failing tests (RED)
- [x] 2. implementation (GREEN)
- [x] 3. refactor, docs

## Progress
- Plan recorded before code changes; scope and checks follow the user's task.
- RED: TestManifest_LintRuleVersions failed with "manifest must include registered lint rules" on the original implementation.
- GREEN: registry versions recorded; targeted regression passed, including registry equality, ordering and version-only SHA change.
- Validation: go build ./..., go vet ./..., go test ./... passed; private-check, hook tests, agent checks and diff whitespace checks passed.

## Decisions / open questions
- The manifest schema already requires rules with non-empty id/version strings; proof schema references the manifest by SHA. No schema changes needed.
- Start each existing rule at version 1; bump when rule behavior changes.

## Friction log
- Default Go cache was unavailable in the sandbox; used a temporary cache. Full tests required an approved rerun outside the sandbox for local HTTP test listeners.
