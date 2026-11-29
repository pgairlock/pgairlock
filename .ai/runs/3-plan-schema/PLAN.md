# Plan JSON schema: plan
Issue: #3 (T3.2)   Spec: .ai/specs/2026-11-28-rehearsal.md   Branch: feat/3-plan-schema

## Agreement (before any code)
- Goal / who benefits: consumers can validate the data in `pgairlock plan --json`.
- Scope: maintainer-approved schema addition, examples, registry, CLI contract tests.
- Out of scope: CLI behavior changes, engine changes, protected fixtures, workflows.
- Success criteria: eight schemas compile; valid plans pass; malformed plans fail; existing red/green and demo V7/V8 CLI data validate.
- Sources of truth: internal/cli/plan.go, pkg/engine/plan/plan.go, rehearsal spec operation table.
- Proof that will be captured: RED test output, targeted GREEN, build/vet/full unit suite and repository checks.

## Phases
- [x] 1. failing tests (RED)
- [x] 2. implementation (GREEN)
- [x] 3. refactor, docs

## Progress
- 2026-11-29: inspected contract and consumers; scope recorded before code.

- 2026-11-29: RED confirmed: schema count 7 instead of 8; CLI and malformed-data test fail on missing plan.v1.json.
- 2026-11-29: GREEN: targeted schema/CLI tests pass, including four existing fixtures and five synthetic cases.
- 2026-11-29: gofmt, build, vet, private-reference gate, hook tests, agent checks and diff whitespace check pass.

- 2026-11-29: full go test ./... passes with approved localhost-listener permission.

## Decisions / open questions
- The CLI exposes unknown as a boolean and findings as code/line/message. Engine OneWay and parse ambiguity reasons are not serialized; this schema describes actual output without adding fields or changing protected goldens.
- CLI lock-none is the empty string; compound operations use '+'. These differ from proof statements.
- Console PlanTable consumes proof.change.statements, not CLI plan data. No web copy needed.

## Friction log
- No dedicated plan-schema spec exists; task authorization and the rehearsal spec bound this addition.

- Sandbox default Go cache was unwritable; used GOCACHE=/tmp/pgairlock-c3p-go-cache. Full suite initially hit denied localhost listeners; rerun with approved sandbox escalation.
