# Changelog

All notable changes are documented here. The format follows [Keep a Changelog](https://keepachangelog.com/en/1.1.0/) and the project uses [Semantic Versioning](https://semver.org/).

## [0.3.0] - UNRELEASED

<!-- Replace UNRELEASED with the tag date (YYYY-MM-DD) in the chore(release): v0.3.0 PR, before the maintainer tags. -->

### Added

- **cli:** `pgairlock doctor` checks the lab and prints a fix for each problem (#278)
- **engine:** Plan and rehearse execution scripts of several segments and batches (#283)
- **probe:** Lock-wait sampler, estimator and judge for lock-attributed stalls (#284)
- **source:** Flyway 13 adapter turns a migrations directory into an execution script (#291)
- **gallery:** Case schema, runner and the Railway plain-index case (#293)
- **cli:** `--from flyway --dir` on `lint`, `plan` and `rehearse` (#300)
- **source:** Prisma Migrate and Drizzle Kit adapters (#301)
- **cli:** `--from prisma` and `--from drizzle`, `--prisma-parse` (#302)
- **gallery:** Generated docs pages and proof provenance (#303)
- **source:** `--pending history` selects Flyway migrations from `flyway_schema_history` (#305)
- **api:** Change requests carry migration sources; one loader for CLI, REST and MCP (#308)
- **gitlab:** CI/CD component runs lint and rehearsal and posts the proof on the merge request (#309)
- **action:** `from`/`dir` inputs rehearse migration sources and publish v2 proofs (#312)
- **ci, clone:** Integration tests on PostgreSQL 14 to 18; clones work on 14 (#313)
- **gallery:** GoCardless case: foreign key recreation queued behind a long read (#314)
- **docs:** Generated CLI, MCP, rule, attack and migration-source reference; docs tests (#315)
- **attack:** ATK-006 holds an autovacuum-style lock while the migration runs (#318) (breaking)
- **packaging:** npm packages, Python wheels and a Homebrew formula can be built from the release archives; none is published yet (#320, #327)
- **console:** Lock-wait bounds for `lock_wait/v1` proofs (#325)
- **gallery:** GitLab case: migration blocked by a wraparound prevention vacuum (#329)
- **source:** Flyway default schema other than `public` (#330)
- **docs:** Comparison pages with dated, sourced claims (#332)
- **docs:** Contributor guide, issue forms and support page (#333)
- **lint:** PGA012 flags a foreign key added without `NOT VALID` (#337) (breaking)
- **source:** `--pending history` for Prisma and Drizzle (#338)
- **lint:** Ignore comments and tool-specific fixes for migration sources (#339)
- **source:** Warn in the proof about a migration Drizzle skips (#340)
- **case-study:** ATK-003 breaks V2 and V7 on the re-run; V10 drops first and is green (#218)

### Changed

- **attack:** ATK-003 breaks when an `IF NOT EXISTS` re-run leaves an invalid index (#214) (breaking)
- **proof:** Evaluation mode `lock_wait/v1`: stall budgets judged on lock-wait bounds (#287)
- **rehearse:** Write `lock_wait/v1` proofs: stall budgets judged on lock-wait bounds (#288) (breaking)
- **proof:** Manifest and proof v2 for execution scripts, source facts in the verdict (#297)
- **attack:** ATK-005b judges the write budget on lock waits (#324) (breaking)
- **rehearse:** Load existing constraints so dropping a foreign key is modelled (#310)
- **engine:** Engine version 0.3.0, PGA001 and PGA006 version 3; existing approvals go stale (#331)

### Fixed

- **plan:** Model `DROP INDEX IF EXISTS` of an index the file creates later (#217)
- **rehearse:** Report a failed clone drop in the proof (#222)
- **action:** Report lint errors with a green proof as a lint failure (#322)
- **cli:** `lab init` repairs roles and config beside a valid template (#335)
- **source:** `REINDEX … CONCURRENTLY` hangs under the Flyway transactional lock and is red (#336)
- **lint:** PGA001 and PGA006 skip tables the same file created under unqualified names (#328)

### Security

- **merge-gate:** A review marker by the PR's own author approves nothing (#224)
- **guard:** Fold Unicode look-alikes before matching protected gates (#273)

### Maintenance

- **ai:** Add two lesson candidates to the inbox (#210)
- **scripts:** Whose-move report from the API and a maintainer-only block label (#211)
- **maintenance:** Weekly queue and health report on a maintenance issue (#212)
- **scripts:** Treat a check with a conclusion as done in pr-queue (#213)
- **ai-review:** Reviewer prompt evals with seeded and clean cases (#215)
- **ruleset:** Keep the main ruleset as code and report drift weekly (#219)
- **stale:** Label inactive PRs after 24 h and close them after 72 h (#220)
- **pr-policy:** Size, stack and WIP limits checked on every PR (#221)
- **skill:** Every command, flag, rule, attack and MCP tool the skill names exists (#223)
- **attack:** Move every attack's status decision into `decide.go` (#225)
- **guard:** Protect attack `decide.go` and lint fixtures; allow creating new gate files (#227)
- **merge-gate:** Review markers come from the pgairlock-reviewer App (#228)
- **specs:** Map v0.3.0 stories and epics to issues (#259)
- **spec:** Failure gallery format, runner and page rules (#274)
- **spec:** Migration sources: adapters with each tool's transaction semantics (#275)
- **spec:** Migration sources: batch boundaries in autocommit segments, rolled-back Prisma rows (#276)
- **ci:** Pass the Claude review to the ai-review gate as an artifact (#279)
- **spec:** Lock-attributed stalls: budgets judge lock waits, latency stays an observation (#281)
- **guard:** Protect `lab/gallery`: new case directories creatable, existing cases sealed (#290)
- **first-proof:** A clean machine reaches the first proof in under 5 minutes (#316, #319)
- **readme:** Lead with the problem, a real proof and a runnable demo (#317)
- **docs:** Compare quoted outputs with real output (#323)
- **spec:** ATK-005b judges the write budget on lock waits (#326)
- **clone:** A slow server no longer expires the lease in the ownership test (#341)

## [0.2.0] - 2026-11-30

### Added

- **load:** Deterministic open-loop replayer for the declared workload (#196)
- **rehearse:** Replay the declared workload during the performance trial (#197)

### Fixed

- **plan, lint:** Forget owners after an unresolved rename; PK nullability in the PGA001 fix text; audit of #140 follow-ups (#206)

### Maintenance

- **ci:** Merge queue — required checks run on merge_group, ai-review checks each PR's evidence (#199)
- **ai-review:** Re-run every failed ai-review run on the head (#205)
- **ci:** Maintainer-dispatched golden-regen workflow (#207)
- **ai-review:** Blind review inputs and a round-limit stop rule (#208)

## [0.1.3] - 2026-11-30

### Fixed

- **rehearse:** Judge probe stalls and gaps in the measured window only (#203)

### Maintenance

- **agents:** Lessons file, WIP by task type, pre-push hook, handoff template (#200)

## [0.1.2] - 2026-11-30

### Added

- **lint:** PGA011 unsafe `NOT NULL` changes; diff derives nullability (#193)

### Fixed

- **render:** Show bidi, zero-width and control characters as visible escapes (#186)
- **clone:** Lease edge cases — name reuse, fencing, crash window, template checks (#194)
- **render:** Show held measurements in Markdown, filter console measures by probe and subject (#191)
- **policy:** Registry fingerprints, load-time freshness, system audit, R08–R10 (#198)

### Documentation

- **readme:** Skimmable README with diagram, catch table, comparison and install (#187)
- **assets:** Architecture diagram, how-it-works strip, social preview, landing page (#188)
- **readme:** Architecture diagram in Components (#189)
- **demo:** Lint and diff terminal GIF (#190)
- **brand:** Checked-chamber logo, two-tone wordmark and favicons (#192)
- **agents:** Test DSN comes from `PGAIRLOCK_TEST_DSN`, loopback only (#195)

## [0.1.1] - 2026-11-30

### Added

- **proof:** Change class and one-way statements (#177)
- **schema:** `plan.v1.json` for `pgairlock plan` output (#181)
- **engine:** Record the declared workload in the manifest and proof (#182)

### Fixed

- **store:** Count running rehearsals by heartbeat, not age (#176)
- **proof:** Unobserved locked tables are amber; no 42P01 before-observations for new tables (#173)
- **spike:** Terminate the cancelled convoy DDL before releasing its lock (#178)
- **engine:** Cancel cancelled statements on the server (#180)
- **lint:** Findings from the e-commerce rehearsal (PGA006 timeout, new tables, UNIQUE constraints) (#174)
- **diff:** Defer inline foreign keys so derived DDL applies (#179)
- SARIF verdict, `--cr` validation, ATK-003 `IF NOT EXISTS` re-run (#140 follow-ups) (#183)
- **plan:** Tracking follow-ups for renames, constraints and qualification (#184)

### Documentation

- **case-study:** Rehearse real e-commerce migrations (#175)
- **readme:** Problem-first intro, what it catches, console screenshots and GIFs (#172)
- **action:** Document the release download with `version` (#185)

### Maintenance

- **web:** Fail on schema/type drift (#165)

## [0.1.0] - 2026-11-29

### Added

- **engine:** Measurement spike: clone, read/write probes, scenarios (#55)
- **proof:** Proof contract, manifest, verdict and envelope (#41)
- **clone:** Fenced clone lease protocol and identifier quoting in clone and probe (#82)
- **policy:** Approval state machine and transactional store (#99)
- **engine:** Parser adapter, operation plan and lint registry with P0 rules (#64)
- **render,action:** Proof Markdown and SARIF renderers, composite GitHub Action (#62)
- Engine train (#65, #72, #74, #76, #81, #83, #85, #89, #90)
- API and console (#60, #61, #75, #84, #88, #91)
- MCP server (#63)
- CLI, release, docs site and demo (#71, #77, #79, #87)
- Adversary and its wiring (#78, #80)
- **cli:** `pgairlock diff` derives DDL from two schema dumps (#135)
- **cli:** `pgairlock diff` plans and lints the derived statements (#141)
- **mcp:** Server-mode MCP backend and `POST /mcp` on serve (#129)
- **cli:** `--version` flag (#145)
- **auth:** Expire console sessions after an idle window (#147)
- **api:** Project rename and soft delete (#146)
- Per-token rehearsal limits and local MCP project scoping (#33) (#151)
- **api:** Idempotency-Key on create-change (#153)
- **workload:** Strict `workload.yaml` loader with a canonical sha (#159)
- **lint:** Report a safe alternative with each P0 finding (#160)
- **engine:** Declared `column_changed` and `row_count_delta` transformations (#149)
- **lint:** Report suppressed findings as ignored with their reason (#166)
- **api:** Declared transformations on change requests reach the rehearsal (#168)

### Fixed

- **rehearse:** Judge correctness and rollback checksums each against their own pair; measure the table of a DELETE or UPDATE (#167)
- **demo:** The compose console demo runs real rehearsals (#171)

- **harness:** Trusted, distinct reviewer approvals and required checks in merge gate (#1)
- **harness:** Pre-commit export keeps staged paths so scanner allowlists apply (#93)
- **harness:** Merge gate evaluates only the latest run of each check (#92)
- **harness:** Merge gate polls while GitHub mergeability is UNKNOWN (#94)
- **ci:** Spike timing tests informational, clone drop survives open connections (#96)
- **harness:** Merge gate retargets stacked PRs before deleting the head branch (#100)
- **harness:** One Codex review is the merge gate for every change (#103)
- **review:** ai-review keeps the gate's exit status (#123)
- **api:** The server derives transactional from the file header (#118)
- **engine:** Lint rule versions are part of the manifest (#121)
- **review:** Newer Codex signal decides; re-run ai-review after the Codex state comment (#127)
- **auth:** Audit failed sign-ins and pin the session cookie attributes (#128)
- **engine:** Adversary runs without a registered invariant are refused (#119)
- **review:** Only P0/P1 Codex findings block (#131)
- **api:** Reject non-positive budgets; project create test (#130)
- **engine:** Sweep abandoned clones at startup (#126)
- **review:** Unresolved Codex findings are judged across the PR's commits (#132)
- **render:** Hostile AI notes render inert in every output (#137)
- **review:** Re-run ai-review only when the Codex state is completed (#139)
- **api:** Per-file size limit and change validation tests (#142)
- **engine:** A cancelled rehearsal still drops its clone (exit-path tests) (#150)
- **cli:** JSON envelope for flag errors and stable exit codes (#156)
- **ci:** ai-review drops Codex threads resolved by a maintainer (#152)
- **hooks:** Harden the agent guard against parent-dir and wrapped mutations (#169)

### Documentation

- **release:** A reproducible v0.1.0 quickstart (#106)
- **security:** Security notes match the verified tests (#116)

### Specifications

- Rehearsal, attacks, approval, authz, injection containment (#54)
- **approval:** Draft edit and delete, DSN-edit revocation, budget delete (#95)
- **workflow:** Delivery workflow enforced by GitHub and CI (#108)

### Tests

- **rehearse:** Longer test lease for the adversary lease tests (#110)
- **api:** Agent token isolation over every route from the OpenAPI document (#109)
- **security:** Secrets never leak into logs, proofs, API or CLI output (#112)
- **harness:** Hook tests cover the full guarded paths and refusals (#113)
- **api:** Developer positive and cross-team controls over every route (#115)
- **cli:** One valid envelope with next_action for every product refusal (#125)
- **security:** Containment on a real clone through rehearse.Run (#122)
- **engine:** ATK-001 selection and inconclusive path (#134)
- **lab:** Integration tests never alter the shared lab roles; one REQUIRE_DB helper (#133)
- **engine:** Read budget held on a plain index; concurrent index pass^3 (#138)
- **render:** Lint SARIF validates against the schema; proof SARIF carries the label (#143)
- **lab:** `lab init` refuses without `--force`; sentinel rows; digest covers every proof field (#144)
- **web:** Fail CI when console schema copies drift from `schema/` (#148)
- **proof:** Schema/Go json-tag parity and not-understood verdict case (#154)
- **action:** Proof publication order, permission guard, comment-before-fail (#155)
- **web:** Hostile `ai_notes` render as inert text in the console (#157)
- **atk001:** Selection and no-clone inconclusive path (#158)
- **api:** Agent change with injection text needs a non-author DBA to approve (#161)
- **rehearse:** ADD FOREIGN KEY probes and budgets both tables (#162)
- **rehearse:** Clone timing observation and ATK-001 outcomes on the lab (#163)
- **render:** Cross-surface parity of Markdown, SARIF and console (#164)

### Maintenance

- Bootstrap repository harness
- gofmt check in the build job (#111)
- **review:** Cross-family AI review check in CI (#114)
- **merge:** A green ai-review check is the approval (#120)
- **review:** Ask Codex to review each new head of a Claude-authored PR (#124)
- **release:** Rehearse the release on every release-affecting PR (#136)
