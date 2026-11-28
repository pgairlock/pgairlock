## What and why
<!-- One paragraph. Link the issue: Closes #N -->

Spec: `.ai/specs/...`

## Change type
<!-- Pick one. `new` or `risk:high` gets two independent reviewers. -->
- [ ] reuse: uses existing building blocks only
- [ ] combine: wires existing blocks in a new way
- [ ] expand: extends an existing block
- [ ] new: introduces a new block or contract

## Evidence card
| Field | Value |
|---|---|
| Requirement / acceptance criterion | |
| Environment (PG version, fixture, seed) | |
| How it was checked (test names, commands) | |
| Expected | |
| Actual | |
| RED before GREEN (test failed on old code) | yes / n.a. |
| What this does NOT prove | |

## Merge danger
<!-- What could break for users if this is wrong? Which gates cover it? -->

## Checklist
- [ ] Spec followed; deviations listed above
- [ ] Tests added first; `go test ./...` and integration tests pass locally
- [ ] No gate, invariant or regression fixture weakened
- [ ] Public contract unchanged, or the change is listed and the spec updated
- [ ] UI change: screenshots attached
