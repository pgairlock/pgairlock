# Contributing

Thank you for helping. This first part is all you need for a first pull request. The [maintainer and agent workflow](#maintainer-and-agent-workflow) below is for people who run the project and for coding agents.

## Your first pull request

You need Git and Go 1.27 or newer. You need Docker only for the lab.

### 1. Pick something small
- Fix a page, an error message or a bug you ran into. Docs fixes need no issue.
- Or take an open issue. Look for the label [`good first issue`](https://github.com/pgairlock/pgairlock/issues?q=is%3Aissue+is%3Aopen+label%3A%22good+first+issue%22). If there is none, [open an issue](https://github.com/pgairlock/pgairlock/issues/new/choose) and ask.
- Comment on the issue before you start, so two people do not do the same work. For anything larger than a small fix, wait for a maintainer to agree on the scope.

### 2. Build and test
Fork the repository on GitHub, then:
```sh
git clone https://github.com/<your-account>/pgairlock.git
cd pgairlock
go build -o bin/pgairlock ./cmd/pgairlock
go test ./...
```
These tests need no database. The web console has its own steps in [`web/README.md`](web/README.md).

### 3. Run the lab (optional for docs changes)
The lab is a local Postgres that pgairlock clones and attacks. Never use a database with real data.
```sh
docker run -d --name pgairlock-lab -p 127.0.0.1:55432:5432 -e POSTGRES_PASSWORD=lab postgres:17 -c log_lock_waits=on -c deadlock_timeout=10ms
until docker exec pgairlock-lab pg_isready -h 127.0.0.1 -U postgres; do sleep 1; done
bin/pgairlock lab init
bin/pgairlock rehearse --file docs/demo/V7__customer_idx.sql --out bin/proof.json
```
The last command ends with a red verdict and exit code 1. That is the expected result: the demo migration blocks writes. If something else fails, run `bin/pgairlock doctor`.

Integration tests use the same lab. Run the package you changed, for example:
```sh
export PGAIRLOCK_TEST_DSN='postgres://postgres:lab@127.0.0.1:55432/postgres?sslmode=disable'
go test -tags integration -count=1 ./pkg/engine/probe
```
CI runs all of them on PostgreSQL 14 to 18. `docker rm -f -v pgairlock-lab` removes the lab.

### 4. Open the pull request
```sh
git switch -c docs/fix-quickstart-typo
git commit -am "docs: fix a typo in the quickstart"
git push -u origin HEAD
```
- Start the title with `feat:`, `fix:`, `docs:`, `test:` or another [Conventional Commits](https://www.conventionalcommits.org/) type. CI checks it.
- For a bug fix, add a test that fails without your change.
- Fill in the template as far as you can. Write `none` where a field does not apply, for example when there is no spec.
- Keep it under 600 changed lines.
- Do not edit existing expected results to make a test pass: `testdata/`, `bad.sql`, `good.sql`, `lab/regression/` and existing `lab/gallery/` cases. Leave the test failing and say so in the pull request.
- If you use a coding agent, it must follow [AGENTS.md](AGENTS.md).

### 5. What happens next
- A maintainer reads the change, starts the checks that do not run on forks by themselves, and merges it. You do not need to set labels.
- An automated review may leave notes. Treat them as suggestions and ask if one is unclear.
- A pull request with no activity for 24 hours is labelled `stale`, and it is closed 48 hours later. **If you work on this in your spare time, open it as a draft**: drafts stay open. When it is ready, ask a maintainer for the `pinned` label. A closed pull request can be reopened.

You do not need the Git hooks from [Local setup](#local-setup); CI runs the same checks. If you install them, also run `export PGAIRLOCK_PRIVATE_OPTIONAL=1`. Without it every commit is refused, because one hook needs a list that only maintainers have.

Questions: [SUPPORT.md](SUPPORT.md). Security problems: [SECURITY.md](SECURITY.md), never a public issue.

# Maintainer and agent workflow

## Workflow
1. **Issue** with acceptance criteria (Given/When/Then), priority and risk labels.
2. **Spec** in `.ai/specs/YYYY-MM-DD-<slug>.md` (template in `.ai/specs/README.md`), reviewed by a reviewer who did not write it. Review notes go to `.ai/specs/reviews/`.
3. **Plan** in `.ai/runs/<date>-<slug>/PLAN.md`: scope, out of scope, success criteria, sources of truth, proof.
4. **Implement** on a branch `<type>/<issue>-<slug>`, test first (RED → GREEN).
5. **Pull request** using the template (evidence card, change type, merge danger). Conventional Commit title.
6. **Checks**: build, unit, integration on PostgreSQL 14, 15, 16, 17 and 18 (one job per version, required as the aggregate `integration (all versions)`), private-check, gitleaks, govulncheck, harness, CodeQL.
7. **Independent review** runs in CI (`.github/workflows/ai-review.yml`, required check `ai-review`) against the diff and `.ai/review-checklist.md` from the base branch. The reviewer is from a different model family than the author: a PR by a Claude agent waits for a Codex review of its head commit, every other PR is reviewed by Claude. The check fails only on a blocker with a `file:line`; invalid or missing review output fails. Review notes are suggestions to verify, not orders.
8. **Converge.** Review rounds 1–3: accepted findings are fixed. From round 4 only **blockers** block the merge (exploitable security flaw, data loss, or a verdict or gate that can report success when it should not); remaining majors are filed as follow-up issues by the maintainer. Maintainer decisions (accepted / rejected with evidence / follow-up issue) are posted as a trusted comment bound to the head commit and passed to the reviewer as data. Trusted markers come only from the `pgairlock-reviewer` GitHub App, never from the account that opened the PR; a marker by the PR's own author approves nothing. Claims about PostgreSQL behaviour are verified against a real server before acting on them.
9. **Squash merge** by a maintainer through `scripts/merge-pr.sh` once checks and reviews pass.

## Work in progress
Limits by task type, counted over open non-draft PRs (`.ai/specs/2026-11-29-delivery-workflow.md`, W4):
- **Shared files, one at a time:** migrations, `schema/*.json`, `pkg/engine/plan/plan.go`, `pkg/engine/rehearse/rehearse.go`, golden files and `lab/regression/`. Wait for the open one to merge, then rebase.
- **Features, at most 3,** each in packages no other open feature PR changes.
- **Docs, research and reviews, at most 6,** not counted against the other two.

A PR takes the strictest class of any path it changes.

## Whose move
`scripts/pr-queue.sh` prints, for every open PR, who acts next (`author`, `ci`, `queue` or `maintainer`) and why. It computes this from the API for the current head commit: the latest run of each check on that commit, unresolved review threads, mergeability and the merge queue. Checks on an older commit do not count. It never merges or labels; `--json` gives the same report for scripts.

State lives in the API, not in labels, because a label records only the moment someone set it. The one state label that matters is `status:blocked`: a maintainer sets and removes it, and `scripts/merge-pr.sh` refuses a PR that carries it.

Every Monday `weekly-maintenance` posts `scripts/weekly-report.sh` on the open issue labelled `maintenance`: the whose-move table, PRs open longer than 48 h, ruleset drift, time from opening to merge, failed runs on `main`, open follow-ups and lesson inbox candidates. Read it once a week instead of reacting to each notification; run it on demand with `gh workflow run weekly-maintenance.yml`.

The branch ruleset is kept as code in `.github/rulesets/main.json`. Change it in GitHub, then refresh the file with `scripts/check-ruleset.sh export "main: PRs with green checks" > .github/rulesets/main.json` in the same PR that explains why; the weekly report flags any drift between the two.

A pull request with no activity for 24 hours is labelled `stale` and closed after another 48 hours (`stale.yml`, hourly). Drafts and PRs labelled `pinned` (maintainers only) are exempt; any push or comment removes `stale`.

`pr-policy` (read from the base commit) checks every PR against the size limit (600 changed lines without lockfiles, generated and golden files; a maintainer may label `size:exception`), stacking (`stack` label, chains of at most 3) and work in progress by class (one shared-file PR, three feature PRs in disjoint Go packages, six docs PRs). The newest PR over a limit is red until the queue shrinks; an hourly job re-runs it. `scripts/pr-policy.sh <PR>` gives the same answer locally.

## Golden files
Golden files under `internal/cli/testdata/` and `pkg/proof/render/testdata/` are regenerated by a maintainer, never in the change that alters the output (`.ai/lessons.md`, L3). An author leaves the stale golden failing and names it in the PR with the regen command. After reviewing the change, a maintainer listed in the `AI_REVIEW_RESOLVERS` repository variable dispatches:
```
gh workflow run golden-regen.yml -f pr=<N> -f tests=all            # or -f tests=TestDiffJSONGolden,TestMarkdownGolden
```
`.github/workflows/golden-regen.yml` runs only from `main` and only for a PR from this repository. It runs the allowlisted `go test -update` tests (`TestMarkdownGolden`, `TestSARIFGoldenAndSchema`, `TestLintJSONGoldenAndExitCodes`, `TestPlanJSONGolden`, `TestProveRendersExampleProofsWithVerdictExitCodes`, `TestDiffJSONGolden`; renderer goldens first) on the PR head with a read-only token, re-runs them without `-update`, and refuses the result if anything other than an added or modified file in those two testdata directories changed (`scripts/golden-regen.sh check`). It then pushes `test: regenerate <files> (maintainer-dispatched)` to the PR branch as `github-actions[bot]` with a `Dispatched-by:` trailer, without force, and comments a report: per-file line counts, for JSON the keys added and removed and the leaf values changed, and the diff. A push made with the workflow token starts no other workflow, so close and reopen the PR (or push a commit) to run the checks on the new head.

## Local setup
```
scripts/install-git-hooks.sh     # private-check + gitleaks pre-commit, Conventional Commit messages, pre-push build/vet/go test -short
docker run -d --name pgairlock-lab -p 127.0.0.1:55432:5432 -e POSTGRES_PASSWORD=lab postgres:17 -c log_lock_waits=on -c deadlock_timeout=10ms
```

The pre-push hook refuses a push whose build, vet or short unit tests fail. In an emergency, bypass it with `PGAIRLOCK_SKIP_PREPUSH=1 git push` (or `git push --no-verify`) and say why in the PR; CI still runs every check.

## Lessons and friction
Recurring problems go to `.ai/lessons.md` (context, problem, rule, applies to; 8 KB limit, checked by `scripts/check-agents.sh`). A new candidate goes to its inbox section first and becomes an entry only after it recurs.

## Changelog and releases
- Commits follow Conventional Commits; `cliff.toml` groups them (feat → Added, fix → Fixed, refactor → Changed, docs, spec, security, tests, maintenance). `CHANGELOG.md` keeps an `## [Unreleased]` section on `main`.
- Preview what the next release contains: `git cliff --unreleased`.
- Cut a release (maintainer):
  1. `git cliff --tag vX.Y.Z -o CHANGELOG.md` turns `[Unreleased]` into `## [X.Y.Z] - date`; review the text.
  2. Write `.github/release-notes/vX.Y.Z.md` (copy `.github/release-notes/TEMPLATE.md`) and commit both as `chore(release): vX.Y.Z` through a pull request.
  3. After merge, tag the merge commit `vX.Y.Z` and push the tag.
- The tag starts `.github/workflows/release.yml`: GoReleaser builds static binaries (linux, darwin, windows; amd64, arm64) with the embedded console (`web/dist` built by the GoReleaser hooks, embedded by the `web` package with `-tags webdist`; `scripts/build-console.sh` does the same for a local binary), `checksums.txt`, SBOMs, the multi-arch image `ghcr.io/pgairlock/pgairlock` (`Dockerfile.release`: distroless, non-root, from the prebuilt binary; the root `Dockerfile` is the from-source build for the docker compose demo), release notes from `.github/release-notes/<tag>.md` (written and reviewed before tagging; a tag without the file fails), and provenance attestations for the archives and the image.
- Verify the release configuration locally without publishing:
  `docker run --rm -v "$PWD:/src" -w /src goreleaser/goreleaser:v2.20.3 release --snapshot --clean`
  then `scripts/check-dist.sh dist` checks the archives and `checksums.txt` against the GitHub Action and runs the resolved binary. `.github/workflows/release-dry-run.yml` does the same rehearsal (plus the snapshot image) on every pull request that touches the release inputs; it is path-filtered, so it is not a required check.
