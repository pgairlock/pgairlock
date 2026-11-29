# Harden agent guard: plan
Issue: #117   Spec: .ai/specs/2026-11-29-delivery-workflow.md, .ai/specs/2026-11-28-attacks-core.md   Branch: fix/117-guard

## Agreement (before any code)
- Goal / who benefits: protect the oracle from additional shell mutation forms.
- Scope: guard.sh shell checks and test-hooks.sh regression inputs; distinguish copy sources from destinations.
- Out of scope: protected oracle edits, workflows, public contracts, dependencies; complete shell interpretation. Hook remains advisory; CODEOWNERS and CI are the gate.
- Success criteria (checkable): parent/root and deeper directory operands, normalized paths, wrappers and listed mutators refuse protected writes; copying protected sources to safe destinations works; all existing cases pass.
- Sources of truth: issue #117, AGENTS.md, delivery workflow W14, attacks-core protected invariants/fixtures.
- Proof that will be captured: every added regression fails against the original guard; full hook suite, check-agents and go build pass.

## Phases
- [x] 1. failing tests (RED)
- [x] 2. implementation (GREEN)
- [x] 3. refactor, docs

## Progress
- Scope agreed through the supplied issue and implementation instruction.

## Decisions / open questions
- No shell input is executed by the tests or guard. Opaque patch/archive writes are refused conservatively.

## Friction log

- RED: all 37 initial added cases failed on the original guard (32 missed refusals and five copy-source false positives). The additional dynamic-copy destination case also returned 0 on the original guard instead of 2.
- GREEN: all hook tests pass, including the existing cases; check-agents and private-check pass.
- Build: default cache was sandbox-blocked; GOCACHE=/tmp/pgairlock-117-go-build go build ./... passed.
- Review: preserve the legacy matcher as a backstop for non-copy commands. Copy operands are checked by role with unknown options and dynamic operands refused. Patch/archive commands are conservatively refused because member paths are opaque.
- Limits: lexical shell checks remain advisory; dynamic shell execution, aliases and symlink resolution are not fully modeled. CODEOWNERS and CI remain the gate.
