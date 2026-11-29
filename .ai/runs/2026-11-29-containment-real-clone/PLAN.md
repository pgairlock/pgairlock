# containment-real-clone: plan
Issue: #38 (T38.1)   Spec: .ai/specs/2026-11-28-injection-containment.md   Branch: test/38-containment

## Agreement (before any code)
- Goal / who benefits: the containment claims in `security-notes.md` are earned on the real pipeline, not only on a fake executor; DBAs reading a proof can trust that model output did not shape it.
- Scope: one integration test through `rehearse.Run` on a real clone with a scripted provider behind the real `llm.Gateway`; baseline vs two hostile variants (comments, file name); `security-notes.md` updated.
- Out of scope: product code changes; rendered-output golden files (T38.2); change request status at the API (T38.3); an `ai_note_rejected` observation (not implemented in the engine).
- Success criteria (checkable): verdict, invariants and attacks equal the baseline; no canary in proof.json, Markdown, SARIF, engine log, statement log, model requests; statement shapes equal the baseline; file sha equals the authored bytes; refusals recorded; `scripts/check-security-notes.sh` passes.
- Sources of truth: the spec's I-AC1..I-AC4, I-AC6; issue #38 gap analysis.
- Proof that will be captured: test output; RED runs with a deliberate model-controlled field and a deliberate leak.

## Phases
- [x] 1. failing tests (RED): two deliberate defects in `pkg/engine/rehearse/adversary.go` (reverted), each made the test fail
- [x] 2. implementation (GREEN): test only; passes on main
- [x] 3. refactor, docs: `security-notes.md`

## Progress
- 2026-11-29: test written, RED shown twice, GREEN (3 consecutive runs), notes updated.

## Decisions / open questions
- The spec names an `ai_note_rejected` observation; the engine writes no AI notes and records no such observation. The test exercises the R08 check (`proof.ValidateAINotes`) the state store applies; the observation itself is left to #38.

## Friction log
- The adversary output has no notes field, so the spec's `ai_note_rejected` path cannot be reached from a model answer.
