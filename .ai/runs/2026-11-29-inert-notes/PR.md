## What and why
Hostile AI notes and rejection reasons could retain bidi and zero-width controls in Markdown reports and PR comments. Reuse the Unicode sanitizer at the rendering boundary and add negative rendering tests. SARIF continues to exclude these fields entirely. Refs #38 (T38.2), #21 (T21.4).

Spec: `.ai/specs/2026-11-28-injection-containment.md`

## Change type
- [x] combine: wires existing blocks in a new way

## Evidence card
| Field | Value |
|---|---|
| Requirement / acceptance criterion | I-AC5; T38.2 and T21.4 |
| Environment (PG version, fixture, seed) | Go unit tests, proof-red example; no database |
| How it was checked | TestHostileAINotesAndRejectionReasonsRenderInert; existing renderer goldens; go build ./..., go vet ./..., go test ./... |
| Expected | Hostile markup inert, Unicode controls visibly escaped, SARIF findings unchanged |
| Actual | Renderer suite passes; full validation recorded in PLAN.md |
| RED before GREEN | yes: 3 subtests failed on raw Unicode controls before the fix |
| What this does NOT prove | Browser rendering: pnpm could not fetch dependencies; no web test added. No live model or database pipeline exercised. |

## Merge danger
Incorrect escaping could damage report readability. Tests preserve readable escaped payloads, evidence citations and the PR marker; existing goldens protect ordinary reports. SARIF baseline equality protects code-generated findings.

## Checklist
- [x] Spec followed; console validation limitation listed above
- [x] Tests added first
- [x] No gate, invariant or regression fixture weakened
- [x] Public contract unchanged
- [ ] Integration tests (not required for this rendering-only change)
