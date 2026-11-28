# proof-contract: plan
Issue: none (track B, foundation F1/F2)   Spec: technical contract §3.1, §3.2, §5, §9   Branch: feat/proof-contract

## Agreement (before any code)
- Goal / who benefits: one machine-checked contract for the Change Proof that every other track (engine, API, MCP, CLI, console) builds on. DBAs get a verdict computed by code; agents get a stable envelope and exit codes.
- Scope:
  - JSON Schemas (draft 2020-12) in `schema/`: proof, manifest, envelope, change-request, attack-params, observation.
  - Valid examples (red, amber, green) and invalid examples.
  - `pkg/proof`: Go types, `ComputeVerdict`, `ValidateAINotes`, `Manifest` + `ManifestSHA`, `Digest`, canonical JSON.
  - `internal/envelope`: envelope type and CLI exit-code mapping.
  - `schema/README.md`.
- Out of scope: generating TS types, a plan schema, persistence, CLI wiring, REST/MCP adapters, rule/attack registries.
- Success criteria (checkable):
  - every file in `schema/examples/` validates; every file in `schema/examples/invalid/` fails validation;
  - `ComputeVerdict` of each valid example equals its stored `verdict`; `Digest` equals its stored `proof_digest`;
  - table tests: red/amber/green rules, `not_checked`/`warnings` never change the color, lower-bound edge cases;
  - `ValidateAINotes` names the offending note for an unknown cite;
  - changing any manifest input changes `ManifestSHA`; reordering rules/attacks does not; the manifest has no clone or time fields;
  - envelope JSON matches the contract keys; exit codes 0/1/2/3/4/5 are mapped;
  - `go build ./... && go vet ./... && go test ./...` green; `scripts/check-private.sh` clean.
- Sources of truth: technical contract §3.1–3.2, §5, §9; `AGENTS.md`.
- Proof that will be captured: test names and `go test -v` results in the PR evidence card.

## Phases
- [x] 1. failing tests (RED)
- [x] 2. implementation (GREEN)
- [x] 3. refactor, docs

## Progress
<!-- one line per step: time, what, commit sha -->
- plan — 5a9950c
- schemas + valid/invalid examples — 3b58b1a
- RED: tests for verdict, manifest, digest, notes, envelope, schema examples (build fails) — 1f7d4e4
- GREEN: `pkg/proof` + `schema` package, example digests filled from code — 55efde9
- GREEN: `internal/envelope` — 194c59b
- deliberate break: disabling the lower-bound-within-budget rule fails 2 verdict cases; reverted
- docs: `schema/README.md` — daa09c0
- review of PR #41 (5 findings accepted): RED regression tests `review_test.go` (16 failing cases) — 0ed7ec4; fix + `statement.subjects` in schema/examples — see PR

## Decisions / open questions
Points the contract did not settle; flagged in the PR for maintainer review.
1. "Migration did not complete" is carried per trial as `migration_completed` (required) + optional `migration_error`.
2. The verdict is recomputed from observations: a `*_ms` evidence value over `budget_ms` makes the invariant broken even if its status says `held`. Non-`*_ms` observations are never compared to budgets.
3. Fail closed: no trials, no required invariant, evidence pointing at a missing observation, a required attack (`ATK-*`/`ADV-*` in `statement.requires`) that was not run, or an error on any observation → amber. An attack that `broke` an undeclared invariant → red.
4. Timestamps are kept as RFC 3339 strings (not `time.Time`) so the digest covers the recorded bytes. Canonical JSON = sorted keys, compact, no HTML escaping, Go number encoding.
5. Manifest includes the file name and a `role` (`forward`/`undo`); files keep execution order; rules/attacks are sorted. Attack params are flat scalars/arrays so canonicalization is unambiguous.
6. Error codes: `proof_red` (1) and `proof_amber` (3) instead of the contract example's `proof_not_green`, so the exit code follows from the code; unmapped codes → 5.
7. Schemas are strict (`additionalProperties: false`); adding an optional field later means producers and schema update together.
8. Adversary attack ids are `ADV-<n>`; catalog ids `ATK-<nnn>[a-z]`.
9. (review) Statements carry required `subjects`; each required invariant kind must exist as a required `<kind>.<subject>` per subject. Known budget kinds map to `probe_stall_ms` + read/write probe; budget evidence must match type, probe and subject, other evidence is supplementary.
10. (review) Duplicate observation ids are dropped as ambiguous (order-independent amber); held attacks need existing, error-free evidence; attack params decode with `UseNumber`.

## Friction log
- Worktree isolation rejects compound shell commands that mention git (`go get`, `git checkout && …`); used `go mod tidy` and single commands.
- The pre-commit gitleaks container cannot resolve a worktree's `.git` file; it reports "0 commits scanned". CI still scans.
