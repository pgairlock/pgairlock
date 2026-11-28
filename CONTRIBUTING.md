# Contributing

## Workflow
1. **Issue** with acceptance criteria (Given/When/Then), priority and risk labels.
2. **Spec** in `.ai/specs/YYYY-MM-DD-<slug>.md` (template in `.ai/specs/README.md`), reviewed by a reviewer who did not write it. Review notes go to `.ai/specs/reviews/`.
3. **Plan** in `.ai/runs/<date>-<slug>/PLAN.md`: scope, out of scope, success criteria, sources of truth, proof.
4. **Implement** on a branch `<type>/<issue>-<slug>`, test first (RED → GREEN).
5. **Pull request** using the template (evidence card, change type, merge danger). Conventional Commit title.
6. **Checks**: build, unit, integration (Postgres 17), private-check, gitleaks, govulncheck, harness, CodeQL.
7. **Independent review** in a fresh context against the spec and `.ai/review-checklist.md`. `risk:high` and `new` changes need two independent reviewers. Review notes are suggestions to verify, not orders.
8. **Squash merge** by a maintainer once checks and reviews pass.

## Local setup
```
scripts/install-git-hooks.sh     # private-check + gitleaks pre-commit, Conventional Commit messages
docker run -d --name pgairlock-lab -p 127.0.0.1:55432:5432 -e POSTGRES_PASSWORD=lab postgres:17 -c log_lock_waits=on -c deadlock_timeout=10ms
```

## Lessons and friction
Recurring problems go to `.ai/lessons/` (context, problem, rule, applies to). A lesson is promoted into `AGENTS.md` only after it recurs.

## Changelog and releases
- Commits follow Conventional Commits; `cliff.toml` groups them (feat → Added, fix → Fixed, refactor → Changed, docs, spec, security, tests, maintenance). `CHANGELOG.md` keeps an `## [Unreleased]` section on `main`.
- Preview what the next release contains: `git cliff --unreleased`.
- Cut a release (maintainer):
  1. `git cliff --tag vX.Y.Z -o CHANGELOG.md` turns `[Unreleased]` into `## [X.Y.Z] - date`; review the text.
  2. Commit `chore(release): vX.Y.Z` through a pull request.
  3. After merge, tag the merge commit `vX.Y.Z` and push the tag.
- The tag starts `.github/workflows/release.yml`: GoReleaser builds static binaries (linux, darwin, windows; amd64, arm64) with the embedded console (`scripts/build-console.sh`, `-tags webdist`), `checksums.txt`, SBOMs, the multi-arch image `ghcr.io/pgairlock/pgairlock` (distroless, non-root), release notes from git-cliff, and provenance attestations for the archives and the image.
- Verify the release configuration locally without publishing:
  `docker run --rm -v "$PWD:/src" -w /src goreleaser/goreleaser:v2.20.3 release --snapshot --clean`
