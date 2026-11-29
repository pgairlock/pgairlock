# Hostile report text: plan
Issue: #38 T38.2, #21 T21.4
Spec: .ai/specs/2026-11-28-injection-containment.md (I-AC5)
Branch: fix/21-inert-notes

## Agreement (before any code)
- Goal / who benefits: reviewers can read hostile model text without active content.
- Scope: negative Go rendering tests for AI notes and rejection reasons in Markdown/PR comments and SARIF; fix failing renderers. Console test only if runnable.
- Out of scope: contracts, dependencies, approval rules, protected attack oracles, other gap tasks, publishing.
- Success criteria: HTML, links, images and mentions stay inert; bidi/zero-width controls are absent; code-generated findings remain unchanged.
- Sources of truth: issue tasks T38.2/T21.4, containment spec I-AC5, existing renderers and console components.
- Proof that will be captured: failing regression test before implementation; passing renderer suite, build, vet and full Go suite; console runner availability.

## Phases
- [x] 1. failing tests (RED)
- [x] 2. implementation (GREEN)
- [x] 3. review and validation

## Progress
- Read repository guidance and containment spec; Markdown is also the PR-comment renderer. SARIF intentionally omits model notes and rejection reasons.

## Decisions / open questions
- Preserve SARIF's code-generated-only findings; test omission against the baseline.

## Friction log
- Console test attempt: pnpm cannot fetch missing dependencies (registry.npmjs.org DNS lookup fails). No unrun web test will be added.

## Validation results
- RED: TestHostileAINotesAndRejectionReasonsRenderInert failed in all three Unicode subtests on the original renderer (27 active-control assertions).
- GREEN: go test ./pkg/proof/render -count=1 passed, including unchanged goldens and readable-text assertions.
- go build ./...: exit 0 (nonfatal module stat-cache write warning in the sandbox).
- go vet ./...: exit 0.
- go test ./...: exit 0 after allowing local test listeners. The initial sandbox run failed only where tests needed to bind localhost ports.
- scripts/check-private.sh, scripts/test-hooks.sh, scripts/check-agents.sh and git diff --check passed.
- Console: pnpm test src/components/proof/proof.test.tsx failed to install missing dependencies (DNS); vitest unavailable. No web test added, per requested scope.
- No protected attack files or public contracts changed; no push.
