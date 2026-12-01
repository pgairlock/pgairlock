# Reviewer prompt evals

Cases for `.github/workflows/reviewer-evals.yml`, which runs the ai-review reviewer prompt (read from `ai-review.yml` on `main`) against fixed diffs, k times each, and reports pass^k and pass@k per case.

Each case directory holds:
- `base`: the full commit sha the reviewer reads the repository at;
- `pr.diff`: the change under review (`git diff` against `base`);
- `expect.json`: `kind` (`seeded` or `clean`), `must_flag` (for `seeded`: `file` and an inclusive `lines` range in the new file where a blocker must be reported) and `why`.

A `seeded` case plants a real defect in otherwise unchanged code; the run passes only with a blocker in each `must_flag` file inside its range. A `clean` case is a correct merged change; the run passes only with no blocker. Scoring is `scripts/reviewer-eval.sh`, tested by `scripts/test-reviewer-eval.sh`.

Run it after changing the prompt, the checklist or the output schema, and compare with the previous run:
```
gh workflow run reviewer-evals.yml -f k=3 -f cases=all
```
Add a case when the reviewer misses a real defect (seeded, from the fix's parent commit) or blocks a correct change (clean). Never put the expected outcome in the diff itself.
