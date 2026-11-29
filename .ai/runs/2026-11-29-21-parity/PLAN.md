# Cross-surface parity: plan
Issue: #21 (T21.2)   Spec: issue #21 acceptance criteria (E04-S07)   Branch: test/21-parity

## Agreement (before any code)
- Goal / who benefits: a DBA never sees the Markdown comment, the SARIF log and the console disagree about a verdict, an invariant status or a measured number.
- Scope: one expected summary per example proof, shared by a Go test (Markdown, SARIF) and a vitest test (rendered ProofView).
- Out of scope: renderer changes, golden files under testdata/, public schemas, CI workflows.
- Success criteria (checkable): each surface is parsed into verdict, invariant statuses/budgets, attack statuses, measured-vs-budget numbers and probe errors and compared with the summary; a failure names the surface and the field.
- Sources of truth: schema/examples/proof-{red,amber,green}.json (console copies in web/src/fixtures, byte-equal by sync.test.ts).
- Proof that will be captured: mutated summaries and a mutated renderer fail with surface+field messages; restored code passes.

## Phases
- [x] 1. failing tests (RED via mutations; renderers already agree)
- [x] 2. implementation (GREEN; no production change)
- [x] 3. refactor, docs

## Decisions / open questions
- Summaries live in pkg/proof/render/parity/summary-<verdict>.json: next to the Go renderer that owns Markdown and SARIF, outside testdata/ and outside schema/ (not a public contract). The web test reads them by path, as sync.test.ts reads ../schema.
- A third test checks each summary against its proof, so an edited example cannot leave a stale summary.
- SARIF has no verdict field: the test checks "results present iff red" and that results name exactly the broken invariants and broke attacks.
- Held measurements are optional per surface: Markdown omits them, the console shows them on green.

## Friction log
- SARIF cannot distinguish amber from green (both have zero proof results). Adding run.properties.verdict needs a golden-file update under testdata/ (protected), so it is left for a human.

## Validation results
- RED: summary mutations (value 1580→1581, attack broke→held, verdict red→amber, amber 150→151, probe_errors dropped, green 18→19) fail with "<surface> surface disagrees with parity/summary for proof-<v>.json: field <f>"; a temporary renderer mutation (measured value ×10 in assess.go) fails markdown and sarif for red and amber.
- GREEN: go build/vet/test ./... pass; pnpm test (163 tests) and pnpm typecheck pass; scripts/check-private.sh passes.
