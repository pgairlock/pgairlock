# Read and write probe budgets: plan
Issue: #18 (T18.1, T18.2)   Spec: .ai/specs/2026-11-28-rehearsal.md   Branch: test/18-probe-budgets

## Agreement (before any code)
- Goal / who benefits: enforce both index budget criteria in the required integration suite.
- Scope: assert the plain-index read budget is held; repeat the concurrent-index rehearsal three times on fresh clones, requiring every run to hold the write budget.
- Out of scope: T18.3, T18.4, engine behavior, contracts, dependencies and CI configuration.
- Success criteria (checkable): R-AC6 checks read held and write broken; R-AC7 passes only when all three independent rehearsals pass every existing assertion.
- Sources of truth: issue #18 tasks T18.1/T18.2; rehearsal spec R-AC6/R-AC7; required integration job in .github/workflows/ci.yml.
- Proof that will be captured: integration-tag vet, build, unit suite and repository gates. Integration execution and RED/GREEN runtime evidence are unavailable without PGAIRLOCK_TEST_DSN.

## Phases
- [x] 1. strengthen integration assertions (runtime RED unavailable)
- [x] 2. compile and statically verify tests (runtime GREEN unavailable)
- [x] 3. review diff and record validation

## Progress
- Plan recorded before test edits, following the user-approved scope.
- Added the read-held assertion and three sequential concurrent-index subtests, retaining every existing assertion per run.
- PASS: go build ./..., go vet ./..., go vet -tags integration ./..., private-check, hook tests, agent checks and git diff --check.
- Unit suite attempted: rehearsal and other engine packages passed; CLI, MCP, golden and LLM adapter tests failed because the sandbox prohibits binding local test-server ports.
- Integration tests were not run: PGAIRLOCK_TEST_DSN is unavailable; no runtime RED/GREEN claim.

## Decisions / open questions
- Use sequential subtests with a new rehearseFile call each time; rehearse.Run creates and cleans up fresh trial clones. No retries or aggregated pass threshold.
- Keep the test in the required integration suite, not the informational spike job.

## Friction log
- No integration DSN is available; database tests will not be run.
- Default Go build cache was blocked by the sandbox; checks used a temporary GOCACHE.

## PR #138 correction agreement
- Goal/scope: enforce T18.1 through performance-trial read observations for public.customer_interactions: a measured maximum within 200 ms and no probe errors or coverage gaps.
- Out of scope: changing the operation plan, required invariants, engine behavior or the concurrent-index test.
- Success/proof: integration-tag vet passes; inspect the assertion against RecordProbeIn's missing-series and migration-window gap observations.
- RED evidence: CI on c4e6124 failed at the read invariant assertion because plain CREATE INDEX requires only the write stall invariant (SHARE blocks writes).
- Runtime verification limitation: no configured integration DSN and local lab port 55432 is unavailable.
- GREEN (static): go vet -tags integration ./... passed with a temporary GOCACHE; targeted integration test compiled but skipped (PGAIRLOCK_TEST_DSN not set).
- PASS: private-reference gate, agent checks and git diff --check. Assertions now require a measured read maximum in the performance trial and reject read errors, lower bounds and coverage gaps.
