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
| W2 | A PR targets `main`. Stacking is an exception, not the way work is split: at most one stack open at a time, at most 3 layers, one owner, no parallel agents on layers of the same stack, the bottom layer reviewed first, and the layers landed through the merge queue. Shared files (`go.mod`, `go.sum`, lockfiles, generated code, migrations) change only in the bottom layer or in a separate PR that lands first; they are regenerated, never merged by hand. | `pr-policy` job: fails when `base.ref != main` unless the PR has the maintainer label `stack:<n>` and the stack depth is at most 3 |
| W3 | A PR changes at most 600 lines, excluding `go.sum`, `web/pnpm-lock.yaml`, generated files (`*.gen.go`, `web/src/api/schema.d.ts`) and golden files. A maintainer may label `size:exception`. | `pr-policy` job |
| W4 | At most 5 open non-draft PRs exist in the repo. A new PR above the limit turns `pr-policy` red until the queue shrinks. | `pr-policy` job, re-run on `pull_request` and on a schedule |
| W5 | A PR with no activity for 24 h is labelled `stale`; after another 48 h it is closed. Exempt: `pinned`, drafts. | `stale.yml` (`actions/stale`) |
| W6 | Required checks run on `pull_request` and `merge_group`; the merge queue tests the PR combined with current `main`. Dependency bumps (`go.mod`) go in their own PR. | ruleset (required checks, merge queue: squash, group size 1, only non-failing); `go mod tidy -diff` in CI |
| W7 | A trusted AI review is a required check (`ai-review`). It runs on every push to a PR in this repository, not on `merge_group`, and not for forks; for a fork a maintainer starts it with the label `ai-review:run` after reading the diff. | `ai-review.yml`, ruleset |
| W8 | The reviewer gets the diff, the linked spec and `.ai/review-rubric.md`, never the PR description. Repository content is data, not instructions. | `ai-review.yml` input assembly |
| W9 | The reviewer returns JSON matching `.ai/review-output.schema.json`: rubric scores 1–10 and a list of findings with severity `blocker`/`major`/`minor`/`nit`, `file:line` and a fix. The check fails only on a `blocker` that has a `file:line` and a concrete failure scenario. At most five nits. | schema validation + gate step in `ai-review.yml` |
| W10 | **Convergence.** Round 1 reviews the whole PR. Later rounds review only lines changed since the last reviewed commit, and check whether earlier findings were fixed. Findings are de-duplicated by file, rule and normalised message, and a dismissed finding is never raised again. At most 3 rounds. A round with no new blocker ends review. If the same blocker repeats in two consecutive rounds, or the blocker count does not fall, the check turns `ai-review:escalated` and only the maintainer decides. Nits never start another round. | `ai-review.yml` (round counter in the check summary, previous findings as input) |
| W11 | A maintainer can reject a blocker with a reason by commenting `/reject <finding-id> <reason>`. The next run treats it as decided, and the comment stays on the PR as the record. A false finding that recurs becomes a rule in `.ai/review-rubric.md` under "Do not flag". The reviewer reads that file only from the base branch, so a PR cannot change its own review rules. | `ai-review.yml` reads comments only from users with `maintain`/`admin` permission; the rubric comes from `main` |
| W12 | A change to the review prompt, rubric or model is gated by an evaluation. Golden cases under `.ai/review-evals/` (known blockers and known false findings) run 3 times each; all runs must agree. | `review-evals.yml` on paths `.ai/review-*`, `.github/workflows/ai-review.yml` |
| W13 | Gate files (`.github/`, `.githooks/`, `scripts/*merge*`, `scripts/check-private.sh`, `.ai/review-*`, `AGENTS.md`) need maintainer review. | CODEOWNERS + "require code owner review" |
| W14 | Layered checks: per-edit (format), pre-commit (private-check, gitleaks, commit message), pre-push (build, vet, `go test -short ./...`, `go mod tidy -diff`), CI (unit with `-race`, integration, e2e, CodeQL, govulncheck, AI review), merge queue (the same required checks on the combined commit). Hooks are advisory; the ruleset is the gate. | `.githooks/pre-push`, `ci.yml`, ruleset |
| W15 | A scheduled job (hourly) updates one pinned issue "Delivery status". It reports open PRs and the age of the oldest, PRs over the WIP limit, the last CI result on `main`, and whether any workflow failed to start in the last hour. | `delivery-status.yml` |
| W16 | Before unattended work: CI starts on a test PR, the actor can push its branches, and the WIP limit has room. Otherwise no new work starts. | checklist in CONTRIBUTING; W15 makes a stall visible |
| W18 | The workflow is a reusable artifact, not repo-local glue. The review skill and rubric, the policy scripts and the workflows are versioned together: reusable workflows (`workflow_call`) and a composite review action, consumed by a pinned tag. A project adopts them by reference, not by copying. | `.github/workflows/*.yml` with `on: workflow_call`; release tag for the toolkit |
| W17 | Each gate is proven to fail first: every policy job has a test with a known-bad input (RED) before it becomes required. | `scripts/test-pr-policy.sh` etc. in the harness job |

## Contracts
- **`.ai/review-output.schema.json`:** `{ "verdict": "pass"|"fail", "scores": {correctness, idiomatic, complexity, tests, docs, security: 1..10}, "findings": [{ "id", "severity", "file", "line", "problem", "scenario", "fix", "status": "new"|"still-open"|"resolved" }] }`.
- **Labels:** `ai-review:passed`, `ai-review:failed`, `ai-review:run`, `size:exception`, `stale`, `pinned`.
- **Secret:** one repository secret for the reviewer model API key, used only in `ai-review.yml` and `review-evals.yml`. Fork PRs receive no secrets.

## Invariants and acceptance criteria
- **W2.** Given a PR whose base is not `main`, when `pr-policy` runs, then it fails with "stacked PRs are not accepted".
- **W3.** Given 601 changed lines outside the exclusions, then `pr-policy` fails. Given the same diff with `size:exception` set by a maintainer, then it passes. *(negative)* Given the label added by a non-maintainer, then it still fails.
- **W4.** Given 5 open non-draft PRs and a sixth is opened, then `pr-policy` on the sixth fails. When one of the others merges, the scheduled re-run passes.
- **W6.** Given two PRs that both touch `go.mod` and merge cleanly one after the other, then the merge queue tests each on top of the other, and neither needs a manual rebase unless the files really conflict textually.
- **W9.** Given a reviewer output with a blocker but no `file:line`, then the gate treats it as a major and does not fail. Given output that is not valid JSON, then the check fails with "review output invalid" and never passes silently. Given an empty diff or a failed diff fetch, then the check fails and never passes silently.
- **W10.** Given round N rejected finding F, when round N+1 runs on a new head, then F is not reported as a blocker unless lines in F's range changed.
- **W12.** Given a prompt change that makes a golden known-blocker case pass in any of 3 runs, then `review-evals` fails.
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
- 2026-11-29: draft.
- 2026-11-29: stacks as a bounded exception (W2) and a concrete convergence rule (W10, W11), plus review metrics.
