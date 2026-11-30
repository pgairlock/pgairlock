# Issue #140 audit

Baseline: `67fab82`, branch `chore/140-audit`, 2026-11-30. Read the issue body and all 13 comments using `gh issue view 140 -R pgairlock/pgairlock --comments` and `--json body,comments`. Repeated items are identified below. FIXED means current code implements the requested behavior; test names identify the regression evidence, not a claim that every integration/browser test was rerun here.

| Item | Status | Evidence |
|---|---|---|
| Body: added inline-FK column must precede indexes, CHECK and UNIQUE constraints | FIXED previously | `8ca02fe` / #179. `pkg/engine/diff/diff.go` separates column creation from FK attachment. `TestInlineForeignKeysDeferredWithoutTheirColumns`; `TestInlineForeignKeysApply/added_column_index`, `/added_column_check`, `/added_column_unique` in `ordering_integration_test.go`. |
| Body: new table's inline FK must follow a separately attached referenced key | FIXED previously | `8ca02fe` / #179. Same deferred-FK phase; `TestInlineForeignKeysApply/new_table_late_primary_key` and `TestForeignKeysFollowTheirReferencedKey`. |
| Duplicate plain CREATE INDEX overwrites tracked owner | FIXED previously | `b076c33` / #184. `plan.classify` only inserts an absent index name; `TestIndexOwnerRequiresResolvedNonconflictingCreate/duplicate` preserves `public.orders`. It does not claim the duplicate SQL will execute successfully. |
| Unknown DROP INDEX IF EXISTS stays Unknown | DECISION | Still deliberately conservative. `plan.Options.Indexes` is partial knowledge, not proof an index is absent; IF EXISTS suppresses only absence errors and does not remove locking if the index exists. `TestPlan_DropIndexAndConstraint` and the rehearsal spec require unknown ownership to stay unknown. Reducing this noise needs a reliable absence contract, not simply treating IF EXISTS as understood. |
| PGA010 misses unqualified possible table rename | FIXED previously | `b076c33` / #184. `pga010/rule.go` tests unsupported CREATE operations separately from unresolved qualification; `TestUnresolvedCreateMayBeRename` in `tracking_test.go`. |
| Live run older than 30 minutes loses concurrency slot | FIXED previously | `8c57656` / #176. `internal/store/runs.go` uses heartbeat freshness; app runs heartbeat lifecycle. `TestRehearse_HeartbeatKeepsLongRunCounting` advances 31 minutes; `TestRun_WithoutHeartbeatReleasesSlot` covers abandonment. |
| column_changed on PK yields mismatched checksum ordering | FIXED previously | `5ea1083` / #167. `rehearse/checksum.go` orders both sides by encoded row when an excluded column belongs to the PK. `TestCorrectness_DeclaredPrimaryKeyChanged`. |
| ATK-004 and correctness-trial checksum pairs cross-compare | FIXED previously | `5ea1083` / #167. `atk004/attack.go` emits `rollback_checksum_reference/restored`; `proof/invariant.go` separates predicates. `TestCorrectness_RollbackChecksumsSeparate`, `TestRollbackAndDataPreservedSeparate`. |
| Schema text must identify column_changed.column as the pre-migration name | STILL OPEN — maintainer approval | `schema/change-request.v1.json:61` and `schema/manifest.v1.json:86` still say only “the column”; their column properties have no description. `rehearse.changedColumns` filters before-side columns; `TestChangedColumns_OneIdentityThroughRenames` proves the intended semantics. Small documentation change, but AGENTS.md explicitly reserves public contracts (`schema/*.json`) for approval. Proposed wording: “column is the pre-migration column name, including when the migration renames it.” No schema or generated web schema copy changed in this audit. |
| Verdict guard for locked table without probe series | FIXED previously | `9c4381c` / #173. `proof.lockCoverageGaps` checks each statement subject against blocking lock modes, required invariants and probe series. `TestEvaluate_LockedTableWithoutProbesIsUnobserved`, `TestEvaluate_LockedTableNeedsProbeSeries`, `TestEvaluate_AccessExclusiveNeedsReadAndWriteSeries`. Limit: the guard relies on recorded subjects; it does not independently recover a subject omitted by the planner. |
| SARIF cannot distinguish amber and green | FIXED previously | `af2216c` / #183. `render.SARIF` writes `runs[0].properties.verdict`; `TestSARIFGoldenAndSchema` asserts red/amber/green, `TestSARIFWithoutVerdictOmitsIt` covers lint-only output. |
| Markdown omits held measurements | FIXED previously | `c498792` / #191. `render/markdown.go` renders held measurement values; `TestMarkdownMeasuredValueNextToBudget`, `TestParityMarkdown` and Markdown goldens. |
| Console measurement ignores probe direction/subject | FIXED previously | `c498792` / #191. `web/src/lib/summary.ts` filters by probe, subject and observation type. `summary.test.ts`: “measures an invariant only by its own probe and subject, taking the largest of those”; subjectless invariant case is also covered. |
| ALTER INDEX RENAME does not update tracked names (two comments) | FIXED previously | `b076c33` / #184. `plan.classify` transfers resolved registry keys and invalidates uncertain/colliding keys; `TestIndexRenameTracking` checks new and old names with both seeded and in-file ownership. |
| Unresolved table rename leaves tracked owners usable | FIXED now | `14eef7d`. Clear index and constraint ownership when the table rename is unknown. `TestUnresolvedTableRenameForgetsOwners` failed on baseline for both `public.orders` (incorrectly moved owner) and `app.orders` (stale owner), then passed; existing resolved-rename tests still pass. |
| Index ownership recorded before table resolution | FIXED previously | `b076c33` / #184. `plan.classify` registers indexes only after resolution checks. `TestIndexOwnerRequiresResolvedNonconflictingCreate/unresolved` and `/resolved`. |
| Constraints inside CREATE TABLE not tracked | FIXED previously | `b076c33` / #184. `TestCreateTableNamedConstraints` covers named inline/table CHECK, UNIQUE, PK and FK with DROP/VALIDATE. Generated names and unsupported/unresolved CREATE remain unknown deliberately. |
| Maintainer moved follow-ups to v0.2 | DECISION / scheduling | Administrative comment, no implementation defect. This audit does not change milestones or close the issue. |
| TestConvoyEarlyReturnWaitsForDDL backend-drain race | FIXED previously | `585fac1` / #178. `lab/cmd/spike/scenarios_integration_test.go` polls client backends for up to 2 seconds and excludes autovacuum; also asserts cancelled DDL did not commit. `5db8f6c` / #180 extends server cancellation to engine sessions. |
| DROP SCHEMA CASCADE then CREATE misclassifies an existing table as new | FIXED previously | `b076c33` / #184. `invalidatesTables` sets `creationUnknown` and clears tracked creations after indirect removal. `TestIndirectRemovalInvalidatesNewTables` covers DROP SCHEMA, DROP OWNED and SET SCHEMA, including before/after creation cases. |
| app,public search path causes invalid new-table exemptions | FIXED previously | `b076c33` / #184. Unqualified CREATE requires confirmed public-only path. `TestUnqualifiedCreateNeedsConfirmedPublicPath` covers both DROP app.notes and self-referencing FK tails; `pga006/newtable_test.go` covers lint exemptions. |
| PGA001 PK USING INDEX advice omits nullable-column scan | FIXED now | `fee8587`. `TestPrimaryKeyFixEstablishesNotNullBeforeAttach` failed on old text, then passed. Advice now sequences backfill, CHECK NOT VALID, VALIDATE, SET NOT NULL using the validated check (PG 12+), then PRIMARY KEY USING INDEX with short lock_timeout. #193 added PGA011 but did not fix this PGA001 text. |
| ATK-003 IF NOT EXISTS leaves invalid index after authored rerun | DECISION — unchanged as requested | `af2216c` / #183 records `invalid_indexes_after_rerun` and warning. `TestRehearse_ATK003RecordsIfNotExistsRerunLeavingInvalidIndex` confirms it. Changing held to broke requires code-owner decision on protected `pkg/engine/attack/atk003/doc.md` and invariant semantics; no oracle edited. |
| Requested README v0.1.2 limitations link update | FIXED previously | `24bc938` / #204 already sets README.md to `[v0.1.3 release notes](.github/release-notes/v0.1.3.md#limitations-in-v013)`. Target file and heading exist. No redundant edit made. |

## Validation

Both new regression tests were observed RED against the old implementations, then GREEN after the fixes. Each implementation item has its own commit. No protected oracle, golden or workflow changed; no golden regeneration is needed.

| Check | Result |
|---|---|
| `gofmt -w` on four changed Go files; final `gofmt -l` | PASS, no remaining formatting differences |
| `go build ./...` | PASS |
| `go vet -tags integration ./...` | PASS |
| `go test ./...` | PASS with authorized local sockets; initial sandbox run failed only on denied loopback listeners |
| `PGAIRLOCK_TEST_DSN=… go test -tags integration ./pkg/engine/plan ./pkg/engine/lint/rules/pga001 ./pkg/engine/diff` | PASS; touched packages have no database-only tests; diff suite executed all inline-FK cases on the lab |
| `PGAIRLOCK_TEST_DSN=… go test -tags integration ./pkg/engine/rehearse -run 'TestCorrectness_(RollbackChecksumsSeparate&#124;DeclaredPrimaryKeyChanged)$' -count=1` | PASS, both checksum findings verified on the lab |
| `scripts/check-agents.sh`, `scripts/test-hooks.sh` | PASS |
| `scripts/check-private.sh` and staged gitleaks commit hooks | PASS for implementation commits; also enforced on final audit commit |
| `git diff --check` | PASS |

All Go commands used `GOCACHE=/private/tmp/pgairlock-140-go-cache` because the sandbox cannot write the default cache. Every database command used `PGAIRLOCK_TEST_DSN=postgres://postgres:lab@127.0.0.1:55432/postgres?sslmode=disable`. The initial sandboxed lab attempt was blocked; the authorized retry passed. Web tests and the entire integration suite were not rerun; console evidence above is inspected code and existing regression tests. #203 (`ac69a29`) additionally limits probe stalls/gaps to the measured window (`TestStallInvariantNeedsWindowCoverage`); it does not resolve any of the maintainer decisions below.

## Remaining work

- Approve the schema description clarification above; no behavioral change is proposed.
- Decide whether unknown IF EXISTS noise warrants an absence-evidence design.
- Decide ATK-003 authored-rerun semantics with the protected oracle's code owner.
- No goldens need regeneration: the full unit suite, including existing golden checks, passes.
