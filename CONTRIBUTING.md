# Contributing

## Workflow
1. **Issue** with acceptance criteria (Given/When/Then), priority and risk labels.
2. **Spec** in `.ai/specs/YYYY-MM-DD-<slug>.md` (template in `.ai/specs/README.md`), reviewed by a reviewer who did not write it. Review notes go to `.ai/specs/reviews/`.
3. **Plan** in `.ai/runs/<date>-<slug>/PLAN.md`: scope, out of scope, success criteria, sources of truth, proof.
4. **Implement** on a branch `<type>/<issue>-<slug>`, test first (RED → GREEN).
5. **Pull request** using the template (evidence card, change type, merge danger). Conventional Commit title.
6. **Checks**: build, unit, integration (Postgres 17), private-check, gitleaks, govulncheck, harness, CodeQL.
7. **Independent review** runs in CI (`.github/workflows/ai-review.yml`, required check `ai-review`) against the diff and `.ai/review-checklist.md` from the base branch. The reviewer is from a different model family than the author: a PR by a Claude agent waits for a Codex review of its head commit, every other PR is reviewed by Claude. The check fails only on a blocker with a `file:line`; invalid or missing review output fails. Review notes are suggestions to verify, not orders.
8. **Converge.** Review rounds 1–3: accepted findings are fixed. From round 4 only **blockers** block the merge (exploitable security flaw, data loss, or a verdict or gate that can report success when it should not); remaining majors are filed as follow-up issues by the maintainer. Maintainer decisions (accepted / rejected with evidence / follow-up issue) are posted as a trusted comment bound to the head commit and passed to the reviewer as data. Claims about PostgreSQL behaviour are verified against a real server before acting on them.
9. **Squash merge** by a maintainer through `scripts/merge-pr.sh` once checks and reviews pass.

## Work in progress
Limits by task type, counted over open non-draft PRs (`.ai/specs/2026-11-29-delivery-workflow.md`, W4):
- **Shared files, one at a time:** migrations, `schema/*.json`, `pkg/engine/plan/plan.go`, `pkg/engine/rehearse/rehearse.go`, golden files and `lab/regression/`. Wait for the open one to merge, then rebase.
- **Features, at most 3,** each in packages no other open feature PR changes.
- **Docs, research and reviews, at most 6,** not counted against the other two.

A PR takes the strictest class of any path it changes.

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
  2. Write `.github/release-notes/vX.Y.Z.md` and commit both as `chore(release): vX.Y.Z` through a pull request.
  3. After merge, tag the merge commit `vX.Y.Z` and push the tag.
- The tag starts `.github/workflows/release.yml`: GoReleaser builds static binaries (linux, darwin, windows; amd64, arm64) with the embedded console (`web/dist` built by the GoReleaser hooks, embedded by the `web` package with `-tags webdist`; `scripts/build-console.sh` does the same for a local binary), `checksums.txt`, SBOMs, the multi-arch image `ghcr.io/pgairlock/pgairlock` (`Dockerfile.release`: distroless, non-root, from the prebuilt binary; the root `Dockerfile` is the from-source build for the docker compose demo), release notes from `.github/release-notes/<tag>.md` (written and reviewed before tagging; a tag without the file fails), and provenance attestations for the archives and the image.
- Verify the release configuration locally without publishing:
  `docker run --rm -v "$PWD:/src" -w /src goreleaser/goreleaser:v2.20.3 release --snapshot --clean`
  then `scripts/check-dist.sh dist` checks the archives and `checksums.txt` against the GitHub Action and runs the resolved binary. `.github/workflows/release-dry-run.yml` does the same rehearsal (plus the snapshot image) on every pull request that touches the release inputs; it is path-filtered, so it is not a required check.
