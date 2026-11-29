## What and why
Cross-surface parity test for the three example proofs (T21.2). Markdown and SARIF (Go, `pkg/proof/render/parity_test.go`) and the rendered console (`web/src/routes/parity.test.tsx`, `ProofView` on the synced fixtures) are each parsed into verdict, invariant statuses and budgets, attack statuses, measured-vs-budget numbers and probe errors, then compared with ONE expected summary per proof. A failure reads `<surface> surface disagrees with parity/summary for proof-<v>.json: field <f>: got …, want …`.

**Where the summaries live:** `pkg/proof/render/parity/summary-{red,amber,green}.json`. They sit next to the renderer that owns Markdown and SARIF, outside `testdata/` (protected oracle) and outside `schema/` (public contract). The web test reads them by path, the same way `sync.test.ts` reads `../schema`. `TestParitySummaryMatchesProof` checks each summary against its proof JSON, so an edited example cannot leave a stale summary behind.

Rules (documented at the top of `parity_test.go`): lists match exactly. Every measured number a surface shows must be in the summary. Every measurement of a non-held invariant must be shown. Held measurements are optional.

**Gaps found between surfaces (no disagreement on the examples, but there are differences):**
- SARIF has no verdict field. Amber and green both give zero proof results, so SARIF cannot tell them apart. The test checks "results present iff red". Adding `runs[0].properties.verdict` would change the SARIF goldens under `testdata/`, so a human needs to decide that.
- Markdown omits the measured value of a held invariant (green: no "write stall 18 ms vs budget 200 ms"). The console shows it.
- The console's `measuredVsBudget` shows only the largest cited `_ms` observation and does not filter by probe direction or subject. Markdown lists every applicable observation. These agree on the examples but could drift on a proof with several stall observations per invariant.

Refs #21

Spec: issue #21 acceptance criteria (E04-S07); plan in `.ai/runs/2026-11-29-21-parity/PLAN.md`

## Change type
- [x] reuse: uses existing building blocks only

## Evidence card
| Field | Value |
|---|---|
| Requirement / acceptance criterion | Given one proof, rendered to Markdown, HTML and SARIF, all show the same verdict and numbers |
| Environment (PG version, fixture, seed) | No database; schema/examples/proof-{red,amber,green}.json and the console fixtures |
| How it was checked (test names, commands) | TestParityMarkdown, TestParitySARIF, TestParitySummaryMatchesProof; vitest `console parity with the Markdown and SARIF renders`; go build/vet/test ./...; pnpm test; pnpm typecheck |
| Expected | All three surfaces match the shared summary |
| Actual | All pass; see PLAN.md validation results |
| RED before GREEN (test failed on old code) | n.a.: the renderers already agree. Mutated summaries and a mutated renderer (measured value ×10) fail with surface + field messages |
| What this does NOT prove | Parity for proofs beyond the three examples; CLI text output; amber vs green on SARIF (SARIF does not carry the verdict) |

## Merge danger
Test-only change. No production code, golden files or public contracts change. If the test is too strict, a later renderer change fails here and has to update a summary in the same PR.

## Checklist
- [x] Spec followed; deviations listed above
- [x] Tests added first; `go test ./...` passes (no database needed)
- [x] No gate, invariant or regression fixture weakened
- [x] Public contract unchanged
- UI change: none (test only)

🤖 Generated with [Claude Code](https://claude.com/claude-code)

https://claude.ai/code/session_01U6zFCTVCjHgvBJ1cNiEWy1
