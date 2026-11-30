## What and why
Add PGA011 for unsafe existing-table NOT NULL changes and derive SET/DROP NOT NULL from schema dumps. Derived SET statements now reach the linter instead of remaining unknown.

Spec: .ai/specs/2026-11-28-rehearsal.md (operation/lock table), supplemented by the requested scope in PLAN.md.

## Change type
- [x] expand: extends the lint registry and schema diff

## Evidence card
| Field | Value |
|---|---|
| Requirement | Detect unsafe ADD/SET; derive nullability DDL; verify scan avoidance |
| Environment | Local PostgreSQL 17.12; 1,000 rows; deterministic batches of 100 |
| Checks | TestNotNull, TestNullability, TestPG17ValidatedCheckSkipsScan, TestInlineForeignKeysApply |
| Expected | Findings with fixes; DDL applies; validated check skips scan while retaining ACCESS EXCLUSIVE |
| Actual | All targeted unit and lab checks pass; server debug diagnostic confirms scan elision |
| RED before GREEN | yes: absent rule and unknown diff failures |
| Does NOT prove | Production timing, all possible check implications, PG versions other than 17.12 |

## Merge danger
PGA011 conservatively reports SET NOT NULL even with a validated check; the documented suppression needs a reason. Named inline nullability constraints remain unknown when their definition changes. DROP NOT NULL DDL is derived, but the existing planner still treats that operation as unknown.

## Checklist
- [x] Scope followed; no new dependencies or flags
- [x] Tests first; build, integration-tag vet and targeted integration pass
- [x] No protected fixture, workflow or README edited
- [x] Private-reference, hook and agent-instruction checks pass
- [ ] Full unit suite green: only TestDiffJSONGolden remains stale
- [ ] Authorized owner regenerates internal/cli/testdata/diff/diff.json (new SET statement, plan and PGA011 finding; no nullability unknown)
