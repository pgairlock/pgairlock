## What and why
Addresses the P2 plan/lint follow-ups in #140, #173 and #174. Track resolved index renames and explicitly named CREATE TABLE constraints; preserve known index owners; invalidate table exemptions after indirect removals; require a confirmed public search path for unqualified exemptions. PGA010 now distinguishes unsupported CREATE forms from unresolved qualification.

Spec: `.ai/specs/2026-11-28-rehearsal.md`

## Change type
- [x] expand: extends existing parser-neutral metadata and plan registries

## Evidence card
| Field | Value |
|---|---|
| Requirement / acceptance criterion | Seven requested tracking and lint cases; uncertain identities stay unknown |
| Environment (PG version, fixture, seed) | Local Go unit tests; no database |
| How it was checked | TestIndexRenameTracking, TestIndexOwnerRequiresResolvedNonconflictingCreate, TestIndirectRemovalInvalidatesNewTables, TestUnqualifiedCreateNeedsConfirmedPublicPath, TestUnresolvedForeignKeyStillNeedsBudget, TestUnresolvedCreateMayBeRename, TestCreateTableNamedConstraints |
| Expected | Accurate known subjects; unknown metadata does not establish ownership or suppress warnings |
| Actual | Targeted suites, full build/vet/unit suite and repository gates pass; no golden changes |
| RED before GREEN | yes: each regression failed before its implementation |
| What this does NOT prove | Runtime database lock behavior; generated constraint names; unsupported SQL semantics |

## Merge danger
More conservative exemptions can add PGA001/PGA006 warnings. Indirect relation effects disable NewTables conservatively. Only explicit constraint names are tracked; the parser adapter exposes these without importing its SDK elsewhere. Unsupported index rename locking remains unknown even when its registry key can be transferred.

## Checklist
- [x] Spec followed; minimal parser metadata extension described above
- [x] Tests added first
- [x] No protected oracle, workflow or rehearsal files modified
- [x] Public schema/API/CLI/MCP contracts unchanged
- [x] Full validation results recorded in PLAN.md
