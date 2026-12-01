# Issue map

Backlog story and epic IDs mapped to GitHub issues in `pgairlock/pgairlock`. Created 2026-11-28, v0.3.0 stories added 2026-12-01; update when issues are added.

| ID | Issue | Title |
|---|---|---|
| E00-S01 | #2 | E00-S01 Repository has an agent harness: AGENTS.md, hooks, CI gates and CODEOWNERS |
| E00-S02 | #3 | E00-S02 Proof contract exists as JSON Schema with generated Go and TypeScript types |
| E00-S03 | #4 | E00-S03 Lab generator builds a deterministic golden template database from a seed |
| E01-S01 | #5 | E01-S01 User signs in and the session expires |
| E01-S02 | #6 | E01-S02 Teams and roles are managed only by the local `pgairlock admin` CLI and every role change is audited |
| E01-S03 | #7 | E01-S03 Users only see projects of their own teams |
| E01-S04 | #8 | E01-S04 Agent receives a project-bound token with the `agent:propose` scope |
| E02-S01 | #9 | E02-S01 Team members manage projects (create, read, update, delete) |
| E02-S02 | #10 | E02-S02 DBA adds environment connections and the secret is stored encrypted |
| E02-S03 | #11 | E02-S03 DBA sets read and write lock budgets per table |
| E03-S01 | #12 | E03-S01 Developer or agent creates a change request with V and U migration files |
| E03-S02 | #13 | E03-S02 Change request moves through statuses only by allowed transitions |
| E03-S03 | #14 | E03-S03 Editing a migration makes the proof and any approval stale |
| E04-S01 | #15 | E04-S01 Linter reports dangerous statements with rule code, line and safe alternative |
| E04-S02 | #16 | E04-S02 Plan shows operation, lock and required invariants for every statement |
| E04-S03 | #17 | E04-S03 Lab clone is created and removed automatically, one at a time |
| E04-S04 | #18 | E04-S04 Rehearsal measures read and write stalls per table under load |
| E04-S05 | #19 | E04-S05 Rehearsal checks data before and after the migration |
| E04-S06 | #20 | E04-S06 Change Proof collects observations, invariant verdicts and what was not checked |
| E04-S07 | #21 | E04-S07 The same proof renders identically in CLI, console, pull request and SARIF |
| E05-S01 | #22 | E05-S01 Old-application attack breaks a change that fails previous-version queries |
| E05-S02 | #23 | E05-S02 Lock convoy and blocked-write attacks reproduce DDL queueing and plain index stalls |
| E05-S03 | #24 | E05-S03 Rollback attack checks that the down migration restores schema and data |
| E05-S04 | #25 | E05-S04 Interrupt attack cancels a concurrent index build mid-phase and verifies the repair procedure |
| E05-S05 | #26 | E05-S05 Boundary-data attack inserts schema-valid edge values and separates setup errors, expected rejections and breaks |
| E05-S06 | #27 | E05-S06 Adversary chooses and parameterizes attack templates without SQL, and code computes the verdict |
| E05-S07 | #28 | E05-S07 After a red proof the agent proposes a fix, at most 3 rounds |
| E06-S01 | #29 | E06-S01 DBA approves a change only with a green proof for the current manifest and never as its author |
| E06-S02 | #30 | E06-S02 Lab target apply supports dry-run and execute with an idempotency key and an `outcome_unknown` state |
| E06-S03 | #31 | E06-S03 Deployment history lists every apply attempt with its outcome |
| E07-S01 | #32 | E07-S01 CLI returns the JSON envelope and stable exit codes |
| E07-S02 | #33 | E07-S02 Agent in any MCP client proposes a change and reads the proof but cannot approve |
| E07-S03 | #34 | E07-S03 The safe-postgres-migrations skill teaches agents to work with pgairlock |
| E08-S01 | #35 | E08-S01 GitHub Action comments the proof on the pull request and uploads SARIF |
| E08-S02 | #36 | E08-S02 Release v0.1.0 ships binaries, a container image and a changelog |
| E09-S01 | #37 | E09-S01 Docs site has a 5-minute quickstart and a page per rule and attack generated from the registry |
| E10-S01 | #38 | E10-S01 Security notes describe agent boundaries and the prompt injection containment results |
| E10-S02 | #39 | E10-S02 Authorization tests prove cross-team isolation and refusal of foreign-role actions |
| E10-S03 | #40 | E10-S03 Integration test covers the full path: sign in, change request, rehearsal, proof, DBA approval |
| E11-S01 | #233 | E11-S01 `pgairlock doctor` checks the local setup and prints the fix for every failure |
| E11-S02 | #234 | E11-S02 Integration tests run on PostgreSQL 14, 15, 16, 17 and 18 in CI |
| E11-S03 | #235 | E11-S03 Homebrew tap, npm and pip packages install the same release binary |
| E11-S04 | #236 | E11-S04 MCP server is listed in the MCP Registry |
| E11-S05 | #237 | E11-S05 A clean-machine run reaches the first proof in under 5 minutes |
| E12-S00 | #238 | E12-S00 Spec: migration sources: one normalised migration unit for every tool |
| E12-S01 | #239 | E12-S01 Flyway adapter and `pgairlock adopt flyway` |
| E12-S02 | #240 | E12-S02 Prisma Migrate adapter |
| E12-S03 | #241 | E12-S03 Drizzle Kit adapter |
| E12-S04 | #242 | E12-S04 Django and Alembic adapters from generated SQL |
| E12-S05 | #243 | E12-S05 MikroORM adapter: static extraction of `addSql` from migration classes |
| E12-S06 | #244 | E12-S06 Spike: Rails migrations |
| E12-S07 | #245 | E12-S07 Report objects the ORM does not declare |
| E13-S00 | #246 | E13-S00 Failure gallery format: sealed regression case plus a docs page per public incident |
| E13-S01 | #247 | E13-S01 Gallery: Railway plain index build on a large table |
| E13-S02 | #248 | E13-S02 Gallery: GoCardless foreign key locking the referenced table |
| E13-S03 | #249 | E13-S03 Gallery: GitLab DDL blocked by anti-wraparound autovacuum |
| E13-S04 | #250 | E13-S04 Gallery: Autumn rollback deadlock and collation change |
| E14-S01 | #251 | E14-S01 GitLab CI template runs lint and rehearsal and posts the proof on the merge request |
| E14-S02 | #252 | E14-S02 Example repository uses the GitHub Action on real migrations |
| E14-S03 | #253 | E14-S03 Comparison pages with dated, sourced claims |
| E00 (epic) | #42 | E00 Epic: Foundations: harness, proof contract and lab data |
| E01 (epic) | #43 | E01 Epic: Accounts, roles and tokens |
| E02 (epic) | #44 | E02 Epic: Projects, connections and lock budgets |
| E03 (epic) | #45 | E03 Epic: Change request lifecycle |
| E04 (epic) | #46 | E04 Epic: Change Proof: lint, plan, clone, rehearsal and proof |
| E05 (epic) | #47 | E05 Epic: Attack catalog and adversary |
| E06 (epic) | #48 | E06 Epic: Approval and lab apply |
| E07 (epic) | #49 | E07 Epic: Agent entry points: CLI, MCP and skill |
| E08 (epic) | #50 | E08 Epic: CI integration and release |
| E09 (epic) | #51 | E09 Epic: Documentation site |
| E10 (epic) | #52 | E10 Epic: Quality and security verification |
| Sprint status (closed) | #53 | Sprint status |
| E11 (epic) | #254 | E11 Epic: Install and run in 5 minutes |
| E12 (epic) | #255 | E12 Epic: Migration sources: ORM and runner adapters |
| E13 (epic) | #256 | E13 Epic: Failure gallery |
| E14 (epic) | #257 | E14 Epic: CI and onboarding beyond GitHub |
| v0.3.0 plan (pinned) | #258 | v0.3.0 plan |
