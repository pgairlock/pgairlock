# Unicode display sanitising: plan
Issue: #102   Spec: .ai/specs/2026-11-28-injection-containment.md   Branch: fix/102-bidi-sanitise

## Agreement (before any code)
- Goal / who benefits: reviewers can see hostile invisible characters in evidence.
- Scope: Markdown prose/code spans, SARIF messages and console displayed strings; Unicode Cf and C0/C1 controls except LF/tab become visible escapes.
- Out of scope: executed/stored SQL, fingerprints, public contracts, protected fixtures, workflows and README.
- Success criteria (checkable): regression tests fail before implementation; required build, vet, Go and console tests/typecheck pass; existing escaping preserved.
- Sources of truth: issue #102 instructions; injection-containment I-AC5; design system.
- Proof that will be captured: RED/GREEN results, full validation and any goldens requiring human regeneration.

## Phases
- [x] 1. failing tests (RED)
- [x] 2. implementation (GREEN)
- [x] 3. refactor, docs

## Progress
- Plan recorded before code, following the scope authorized in issue #102.

- RED: TestRenderInvisibleUnicode failed on raw SQL/file controls and incomplete prose coverage; SARIF messages failed for each control class. Console helper tests failed against identity implementation; component assertions failed on raw controls. TestSARIFUnsafeFileIdentity separately failed before URI encoding.
- GREEN: renderer tests including existing goldens pass; full Go build, vet and test suite pass. Console: 190 tests pass and typecheck passes. gofmt and diff whitespace check pass.
- Gates: private-reference, hook tests, AGENTS router/size and security-note references checked.
- Goldens needing regeneration: none. No protected files, workflows or README edited.

## Decisions / open questions
- Preserve the existing visible Go escape spelling, with Markdown escaping applied afterward.
- SARIF notes remain excluded from findings; file URIs retain identity through percent encoding of unsafe characters.
- Console sanitises at rendering sites, leaving API/cache and action payloads unchanged.

## Friction log

- Initial sandbox validation could not access the default Go cache/local test listeners; final full Go checks passed with approved normal host access. Locked console dependencies installed after the sandbox install failed.
