## What and why
Audit every #140 follow-up against current implementation and regression tests. Fix two remaining small defects: unresolved table renames now discard uncertain index/constraint ownership, and PGA001 explains how to establish NOT NULL before attaching a primary key with USING INDEX. README already has the requested v0.1.3 link.

Spec: `.ai/specs/2026-11-28-rehearsal.md`. Full disposition: `AUDIT.md`. Refs #140; do not close while maintainer decisions remain.

## Change type
- [ ] reuse
- [ ] combine
- [x] expand: strengthen existing tracking and guidance
- [ ] new

## Evidence card
| Field | Value |
|---|---|
| Requirement / acceptance criterion | #140 unresolved table rename and nullable-PK repair guidance |
| Environment | Go; local PostgreSQL lab, loopback only |
| How checked | `TestUnresolvedTableRenameForgetsOwners`, `TestPrimaryKeyFixEstablishesNotNullBeforeAttach`; full commands/results in AUDIT.md |
| Expected | Unknown rename cannot preserve assumed owners; PK guidance establishes non-nullness before attach |
| Actual | Both regression tests pass after their fixes |
| RED before GREEN | Yes, each new test failed on the previous implementation |
| What this does NOT prove | Does not infer unknown search paths, prove index absence, or change ATK-003 policy; no production traffic claims |

## Merge danger
Unresolved renames deliberately cause more conservative later plans. Advice text may affect consumers comparing exact fix strings. No public contracts, workflows, protected fixtures or goldens edited.

## Checklist
- [x] Spec followed; maintainer-only items recorded in AUDIT.md
- [x] Tests added first; validation results recorded in AUDIT.md
- [x] No gate, invariant or regression fixture weakened
- [x] Public contract unchanged
- [ ] UI change: n.a.
