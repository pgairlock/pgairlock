# Contributing

## Workflow
1. **Issue** with acceptance criteria (Given/When/Then), priority and risk labels.
2. **Spec** in `.ai/specs/YYYY-MM-DD-<slug>.md` (template in `.ai/specs/README.md`), reviewed by a reviewer who did not write it. Review notes go to `.ai/specs/reviews/`.
3. **Plan** in `.ai/runs/<date>-<slug>/PLAN.md`: scope, out of scope, success criteria, sources of truth, proof.
4. **Implement** on a branch `<type>/<issue>-<slug>`, test first (RED → GREEN).
5. **Pull request** using the template (evidence card, change type, merge danger). Conventional Commit title.
6. **Checks**: build, unit, integration (Postgres 17), private-check, gitleaks, govulncheck, harness, CodeQL.
7. **Independent review** in a fresh context against the spec and `.ai/review-checklist.md`. `risk:high` and `new` changes need two independent reviewers. Review notes are suggestions to verify, not orders.
8. **Converge.** Review rounds 1–3: accepted findings are fixed. From round 4 only **blockers** block the merge (exploitable security flaw, data loss, or a verdict or gate that can report success when it should not); remaining majors are filed as follow-up issues by the maintainer. Maintainer decisions (accepted / rejected with evidence / follow-up issue) are posted as a trusted comment bound to the head commit and passed to the reviewer as data. Claims about PostgreSQL behaviour are verified against a real server before acting on them.
9. **Squash merge** by a maintainer through `scripts/merge-pr.sh` once checks and reviews pass.

## Local setup
```
scripts/install-git-hooks.sh     # private-check + gitleaks pre-commit, Conventional Commit messages
docker run -d --name pgairlock-lab -p 127.0.0.1:55432:5432 -e POSTGRES_PASSWORD=lab postgres:17 -c log_lock_waits=on -c deadlock_timeout=10ms
```

## Lessons and friction
Recurring problems go to `.ai/lessons/` (context, problem, rule, applies to). A lesson is promoted into `AGENTS.md` only after it recurs.
