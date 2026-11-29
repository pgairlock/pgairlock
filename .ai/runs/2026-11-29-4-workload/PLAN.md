# Workload loader: plan
Issue: #4 (T4.1 subset)   Spec: .ai/specs/2026-11-28-rehearsal.md   Branch: feat/4-workload

## Agreement (before any code)
- Goal / who benefits: declare reproducible synthetic workload inputs for future rehearsal integration.
- Scope: lab/workload.yaml, strict file loader in pkg/engine/workload, canonical Sha(), inline unit inputs.
- Out of scope: execution, manifest/workload_sha wiring, rehearsal, public contracts, protected oracles, dependencies.
- Success criteria: reject unknown/duplicate keys, extra documents, missing fields, invalid ranges and weights; equivalent YAML hashes equally and content changes alter SHA.
- Sources of truth: user scope; rehearsal spec Workload section; existing YAML dependency in go.mod.
- Proof that will be captured: RED package test, GREEN unit tests, gofmt, build, vet, full unit suite and repository gates.

## Phases
- [x] 1. failing tests (RED)
- [x] 2. implementation (GREEN)
- [x] 3. refactor, docs

## Decisions / open questions
- offered_qps: integer 1..1,000,000; concurrency: integer 1..1024; seed: integer 0..MaxInt64, required.
- Mix: ordered named SQL templates, positive integer percentage weights totaling 100; each parameter declares uniform_int with inclusive nonnegative min/max bounds.
- Hot tables: nonempty unique names. SQL is declarative text, not parsed or executed by this loader.
- Canonical content: JSON of the typed configuration with fixed field order; list order and SQL text are significant; YAML key order, comments and formatting are not.

## Progress
- Plan recorded before tests and implementation; scope supplied by user.
- RED: go test ./pkg/engine/workload failed with undefined Config/Load.
- GREEN: workload tests pass, including invalid files, hash stability/sensitivity and shipped YAML.
- Validation: gofmt, go build ./..., go vet ./..., go test ./... passed.
- Repository gates: check-private.sh, test-hooks.sh, check-agents.sh passed.
- Build/vet used GOCACHE in /tmp. Full tests passed on an approved elevated retry because the sandbox denied existing loopback-listener tests.

## Friction log
- Default Go build cache was sandbox-restricted; used a temporary cache. Existing listener tests required an elevated retry.
