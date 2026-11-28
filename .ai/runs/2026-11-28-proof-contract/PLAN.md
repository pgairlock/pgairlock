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
- [ ] 1. failing tests (RED)
- [ ] 2. implementation (GREEN)
- [ ] 3. refactor, docs

## Progress
<!-- one line per step: time, what, commit sha -->

## Decisions / open questions

## Friction log
