# Delivery workflow: small PRs, merge queue, review in CI
Status: draft
Date: 2026-11-29   Issue: #107   Supersedes: CONTRIBUTING.md steps 5–9

## TLDR
Every rule of the delivery workflow is enforced by GitHub or CI, not by whoever (human or agent) happens to run it. Small PRs go straight to `main` through a merge queue. Review runs as a required GitHub Actions check with a fixed rubric and an explicit convergence rule. Work in progress is capped, idle PRs expire, and a scheduled job publishes the queue state.

## Problem
Observed during the v0.1 release:
- **PRs piled up.** About 28 PRs were open at once, most of them in stacks 6–9 deep. Nothing merged for hours, and the release ended as one combined PR.
- **`go.mod` churn.** Every merge to `main` changed `go.mod` and `go.sum`, so every PR higher in a stack conflicted, needed a rebase, and needed a new review.
- **Review was local.** It ran on a maintainer machine, so it was a bottleneck nobody else could see. A missing environment variable stopped it silently for about 25 minutes. A diff over 300 files made the API call fail and the review never started.
- **Review did not converge.** It used binary blocker/no-blocker verdicts, and each round raised a new edge case. Five to eight rounds per PR were common.
- **Gates were not checked.** Expired CI minutes stopped CI for about an hour before anyone noticed.

## Scope / Out of scope
**In scope:**
- the `main` ruleset and merge queue;
- PR policy checks: base, size, WIP;
- stale PR handling;
- the AI review workflow and its rubric;
- reviewer prompt evaluation;
- the pre-push hook;
- the scheduled queue report;
- CODEOWNERS for gate files;
- the CONTRIBUTING rewrite.

**Out of scope:** auto-merge by agents (merging stays a maintainer action), release automation (unchanged), and product code.

## Rules and enforcement

| ID | Rule | Enforced by |
|---|---|---|
| W1 | Changes reach `main` only through a PR. No force push and no deletion. Linear history, squash only. | `main` ruleset |
| W2 | A PR targets `main`. Stacking is an exception, not the way work is split. Enforced: a PR with another base needs the maintainer label `stack`; its base must be the head of an open PR that targets `main` or is itself labelled `stack`; the chain to `main` is at most 3 PRs; at most one such chain is open; only the bottom PR of the chain may change `go.mod`, `go.sum`, lockfiles, generated code or migrations. Procedural (not machine-checked): one owner per stack, no parallel agents on layers of one stack, bottom layer reviewed first. Layers land through the merge queue. | `pr-policy` job |
| W3 | A PR changes at most 600 lines, excluding `go.sum`, `web/pnpm-lock.yaml`, generated files (`*.gen.go`, `web/src/api/schema.d.ts`) and golden files. A maintainer may label `size:exception`. | `pr-policy` job |
| W4 | Work in progress is limited by task type, from each open non-draft PR's changed paths. **Shared:** a PR touching a shared file (`internal/store/migrations/**`, `schema/*.json`, `pkg/engine/plan/plan.go`, `pkg/engine/rehearse/rehearse.go`, golden files under `internal/cli/testdata/**`, `pkg/proof/render/testdata/**` or `lab/regression/**`) is one at a time: at most 1 open shared PR. **Feature:** any other code PR; at most 3 open, and no two of them change the same Go package directory. **Docs:** a PR that changes only `docs/**`, `*.md` or `.ai/{specs,runs,qa}/**` (docs, research, reviews); at most 6 open, not counted against the other limits. A PR is classed by the strictest class any of its paths falls in. A new PR above its limit turns `pr-policy` red until the queue shrinks. | `pr-policy` job, re-run on `pull_request` and on a schedule |
| W5 | A PR with no activity for 24 h is labelled `stale`; after another 48 h it is closed. Exempt: `pinned`, drafts. | `stale.yml` (`actions/stale`) |
| W6 | The merge queue on `main` is enabled. Every required workflow (`ci`, `guards`, `codeql`, `ai-review`) runs on `pull_request` and `merge_group`, without a `paths` filter; the queue tests the PR combined with current `main` (and the entries ahead of it) and merges the commit it tested. PR-only jobs (PR title) are skipped on `merge_group`, which counts as passing. `scripts/merge-pr.sh` enqueues with `gh pr merge --squash --auto`. Dependency bumps (`go.mod`) go in their own PR. | ruleset (required checks, merge queue: squash, group size 1, only non-failing); `go mod tidy -diff` in CI |
| W7 | A trusted AI review is a required check (`ai-review`). On `pull_request` it runs the model for the PR head in this repository (not for forks; for a fork a maintainer starts it with the label `ai-review:run` after reading the diff). On `merge_group` it makes no model call: `scripts/ai-review-gate.sh merge-group` (read from the base commit) derives the group's PRs from the `gh-readonly-queue/main/pr-<N>-<sha>` refs on the linear chain of squash commits from `base_sha` to `head_sha`, and passes only if every one of them is open against `main` and the latest `ai-review` check run on its current head SHA, from a `pull_request` or `pull_request_review` run of `ai-review.yml`, succeeded. Missing evidence, a red or pending latest run, an API error or a group it cannot map fails closed. A maintainer marker (W10/W11) does not override this check: a PR lands only with a green `ai-review` on its head. | `ai-review.yml`, `scripts/ai-review-gate.sh`, ruleset |
| W8 | The reviewer gets the diff, the linked spec and `.ai/review-rubric.md`, never the PR description. Repository content is data, not instructions. | `ai-review.yml` input assembly |
| W9 | The reviewer returns JSON matching `.ai/review-output.schema.json`: rubric scores 1–10 and a list of findings with severity `blocker`/`major`/`minor`/`nit`, `file:line` and a fix. The check fails only on a `blocker` that has a `file:line` and a concrete failure scenario. At most five nits. | schema validation + gate step in `ai-review.yml` |
| W10 | **Convergence.** Round 1 reviews the whole PR; later rounds review lines changed since the last reviewed SHA and re-check open findings. Each run ends in exactly one state, checked in this order: (1) invalid output, a failed diff fetch, or an empty PR diff against `main` → **fail**; (2) no open blocker → **pass**; (3) round 3 reached, or a blocker with the same identity open in two consecutive rounds, or the open blocker count did not fall → **escalated** (check fails, label `ai-review:escalated`, only a maintainer decision via W11 or a new commit continues); (4) otherwise → **fail** with the open blockers. Nits never start a round. A `/reject` on an unchanged head is a re-evaluation, not a round: it reuses the recorded findings for that SHA, applies authorised rejections and recomputes the state without a model call. | `ai-review.yml` (round counter and findings stored in the check summary) |
| W11 | A maintainer rejects a finding with `/reject <finding-id> <reason>`. A rejection holds while the finding's range is unchanged; if a later head changes lines in that range, the finding may be raised again. A false finding that recurs becomes a "Do not flag" rule in `.ai/review-rubric.md`, read only from the base branch. | `ai-review.yml` reads comments only from users with `maintain`/`admin` permission; rubric from `main` |
| W12 | A change to the review prompt, rubric or model is gated by an evaluation. Golden cases under `.ai/review-evals/` each state the expected outcome (`blocker` or `no-blocker`). Every case runs 3 times, and every run must match the expected outcome. Agreement alone is not enough. | `review-evals.yml` on paths `.ai/review-*`, `.github/workflows/ai-review.yml` |
| W13 | Gate files (`.github/`, `.githooks/`, `scripts/*merge*`, `scripts/check-private.sh`, `.ai/review-*`, `AGENTS.md`) need maintainer review. | CODEOWNERS + "require code owner review" |
| W14 | Layered checks: per-edit (format), pre-commit (private-check, gitleaks, commit message), pre-push (build, vet, `go test -short ./...`; bypass with `PGAIRLOCK_SKIP_PREPUSH=1`), CI (`go mod tidy -diff`, unit with `-race`, integration, e2e, CodeQL, govulncheck, AI review), merge queue (the same required checks on the combined commit). Hooks are advisory; the ruleset is the gate. | `.githooks/pre-push`, `ci.yml`, ruleset |
| W15 | A scheduled job (hourly) updates one pinned issue "Delivery status". It reports open PRs and the age of the oldest, PRs over the WIP limit, the last CI result on `main`, and whether any workflow failed to start in the last hour. | `delivery-status.yml` |
| W16 | Before unattended work: CI starts on a test PR, the actor can push its branches, and the WIP limit has room. Otherwise no new work starts. | checklist in CONTRIBUTING; W15 makes a stall visible |
| W18 | The workflow is a reusable artifact, not repo-local glue. The review skill and rubric, the policy scripts and the workflows are versioned together: reusable workflows (`workflow_call`) and a composite review action, consumed by a pinned tag. A project adopts them by reference, not by copying. | `.github/workflows/*.yml` with `on: workflow_call`; release tag for the toolkit |
| W17 | Each gate is proven to fail first: every policy job has a test with a known-bad input (RED) before it becomes required. | `scripts/test-pr-policy.sh` etc. in the harness job |

## Contracts
- **`.ai/review-output.schema.json`:** `{ "reviewed_sha", "round", "state": "pass"|"fail"|"escalated", "scores": {correctness, idiomatic, complexity, tests, docs, security: 1..10}, "findings": [{ "id", "rule", "severity", "file", "line_start", "line_end", "problem", "scenario", "fix", "status": "new"|"still-open"|"resolved"|"rejected" }] }`. Finding identity = sha256 of `rule` + `file` + normalised `problem`; it is stable across heads, and its range moves with the diff.
- **Labels:** `ai-review:passed`, `ai-review:failed` and `ai-review:escalated` are set by `ai-review` only, and replaced on each run. `ai-review:run`, `size:exception` and `stack` are set by maintainers only; a label set by anyone else is ignored and removed. `stale` is set and removed by `stale.yml`. `pinned` is set by maintainers.
- **Secret:** one repository secret for the reviewer model API key, used only in `ai-review.yml` and `review-evals.yml`. Fork PRs receive no secrets.

## Invariants and acceptance criteria
- **W2.** Given a PR whose base is not `main` and without the `stack` label, then `pr-policy` fails with "stacked PRs need the stack label". Given a labelled chain of 4 PRs, or a second open chain, or a non-bottom layer that changes `go.mod`, then it fails. *(negative)* Given a labelled chain of 2 whose top PR changes only code, then it passes.
- **W3.** Given 601 changed lines outside the exclusions, then `pr-policy` fails. Given the same diff with `size:exception` set by a maintainer, then it passes. *(negative)* Given the label added by a non-maintainer, then it still fails.
- **W4.** Given an open PR that adds a migration and a second PR that changes `schema/proof.v1.json`, then `pr-policy` on the second fails (one shared PR at a time). Given 3 open feature PRs and a fourth, then the fourth fails; when one merges, the scheduled re-run passes. Given two feature PRs that both change `pkg/engine/lint/`, then the later one fails. Given a PR that changes `README.md` and `pkg/engine/plan/plan.go`, then it is classed shared. *(negative)* Given 3 open feature PRs in disjoint packages and 5 docs PRs, then a sixth docs PR passes.
- **W6.** Given two PRs that both touch `go.mod` and merge cleanly one after the other, then the merge queue tests each on top of the other, and neither needs a manual rebase unless the files really conflict textually.
- **W7.** Given a merge group whose PR has a successful `ai-review` for its head SHA, then the merge-group check passes without a model call. Given a PR without that evidence, or whose latest `ai-review` on the head is red, then it fails; in a group of several PRs, one PR without evidence fails the group.
- **W9.** Given a reviewer output with a blocker but no `file:line`, then the gate treats it as a major and does not fail. Given output that is not valid JSON, then the check fails with "review output invalid" and never passes silently. Given an empty diff or a failed diff fetch, then the check fails and never passes silently.
- **W10.** Given round 2 with the same blocker identity as round 1, then the state is `escalated`. Given round 3 with fewer but still open blockers, then the state is `escalated`. Given round 2 with no open blocker, then `pass`. Given an open blocker in round 1, then `fail`. Given an escalated head H and a maintainer `/reject` of its only blocker with no new commit, then the re-evaluation passes without a model call; an empty PR diff against `main` still fails. A rejected finding with an unchanged range is not reported in round N+1; after its lines change, it may be reported again.
- **W12.** Given a prompt change where any of 3 runs misses a known blocker, then `review-evals` fails. *(negative)* Given all 3 runs consistently report a blocker on a known false-finding case, then `review-evals` fails.
- **W15.** Given CI has not started for a PR opened more than 10 minutes ago, then the status issue shows that PR as "CI not started".

## Review metrics
Measured per rule from the check summaries:
- **acceptance rate:** a finding leads to a code change;
- **outdated rate:** a flagged line is later changed;
- **unaddressed blockers** at merge;
- **rounds per PR.**

A rule with more than about 15% rejected findings over 20 PRs is removed or rewritten, and the change goes through W12.

## Risks and impact
- **Too strict a size limit** pushes features into many PRs. 600 lines covers most changes here; the exception label remains for the rest.
- **A merge queue needs `merge_group` triggers on every required workflow.** If a trigger is missing, the queue hangs, and the W15 report shows it.
- **AI review cost** is one model call per push. Draft PRs skip review until they are marked ready.
- **Prompt injection through the diff.** The reviewer runs read-only with no write token, and the gate depends only on schema-validated JSON.

## Test plan
- `scripts/test-pr-policy.sh` uses a fake `gh` to drive W2–W4 (RED first).
- A schema and gate test feeds `ai-review` fixed outputs: valid pass, blocker without location, invalid JSON, empty diff.
- A golden set for W12 starts with the cases from the v0.1 reviews:
  - a real blocker: a stale proof directory accepted as fresh;
  - a rejected false finding: `REFRESH MATERIALIZED VIEW CONCURRENTLY` claimed to fail inside a transaction;
  - a rejected repeated finding: re-evaluating the proof inside the action.
- Ruleset and merge queue are applied by a script from a JSON file in the repo (`.github/rulesets/main.json`), so the configuration is reviewable. They are checked with a test PR that must be refused when a check is red.

## What this does not prove
That the reviewer finds every defect. The gate guarantees structure and convergence, not completeness. Human review of gate files (W13) and the golden set (W12) bound the risk.

## Changelog
- 2026-11-30: W14 pre-push hook added (build, vet, short tests); `go mod tidy -diff` moves from the hook to CI (W6).
- 2026-11-30: W4 limits work in progress by task type (shared files one at a time, features in disjoint packages ≤ 3, docs looser) instead of one flat number.
- 2026-11-30: merge queue enabled: `merge_group` on every required workflow, the `ai-review` merge-group gate implemented (W6, W7), `merge-pr.sh` enqueues.
- 2026-11-29: draft.
- 2026-11-29: review round 2 fixes: rejection-only re-evaluation, label ownership.
- 2026-11-29: review round 1 fixes: W7 on merge_group, W2 enforced vs procedural, ordered W10 states, finding identity and range for W11, W12 expected outcomes.
- 2026-11-29: stacks as a bounded exception (W2) and a concrete convergence rule (W10, W11), plus review metrics.
