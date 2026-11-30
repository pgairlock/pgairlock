## What and why
Closes #102. Invisible Unicode format and control characters in evidence become visible escapes in Markdown prose/code spans, SARIF message text and console text/accessible labels. SARIF artifact locations encode unsafe characters without changing file identity or fingerprints. Source evidence and action payloads remain unchanged.

Spec: `.ai/specs/2026-11-28-injection-containment.md` (I-AC5)

## Change type
- [x] expand: extends an existing block

## Evidence card
| Field | Value |
|---|---|
| Requirement / acceptance criterion | #102: bidi, zero-width, other Cf and C0/C1 controls cannot conceal displayed evidence |
| Environment (PG version, fixture, seed) | Unit tests, schema proof examples; no database required |
| How it was checked (test names, commands) | TestRenderInvisibleUnicode, TestSARIFUnsafeFileIdentity, TestDisplayPreservesReadableUnicode; console display helper and ProofView tests; build/vet/full Go suite; pnpm test/typecheck |
| Expected | Visible escapes, preserved escaping and source bytes; existing goldens unchanged |
| Actual | See PLAN.md validation record |
| RED before GREEN (test failed on old code) | yes |
| What this does NOT prove | Every Unicode confusable is detected; text outside these renderers is sanitised |

## Merge danger
A missed rendering site could conceal evidence. Go table tests cover SQL, file names, notes, errors and rejection reasons; console tests cover the helper, notes and the full proof view. Existing tests cover escaping, decision payloads and report parity.

## Checklist
- [x] Spec followed; display-only scope from #102
- [x] Tests added first; validation recorded in PLAN.md (integration not required for render-only changes)
- [x] No gate, invariant or regression fixture weakened
- [x] Public contract unchanged
- [ ] UI change: screenshots attached (not captured; DOM regression tests used)
