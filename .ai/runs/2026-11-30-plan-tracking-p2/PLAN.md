# Plan tracking P2: plan
Issue: #140, #173, #174   Spec: .ai/specs/2026-11-28-rehearsal.md   Branch: fix/plan-tracking-p2

## Agreement (before any code)
- Goal / who benefits: preserve accurate, fail-closed lock subjects and lint warnings.
- Scope: seven requested plan/lint follow-ups; expose explicitly named CREATE TABLE constraints through the parser adapter as needed.
- Out of scope: generated constraint names, database catalog inference, public contracts, protected oracles, workflows, rehearsal implementation, push/merge.
- Success criteria (checkable): renamed index owners resolve; explicit create constraints resolve; uncertain or duplicate index ownership never replaces facts; indirect removals invalidate new-table exemptions; only confirmed public search paths permit unqualified exemptions; PGA010 warns on unresolved but supported creates.
- Sources of truth: user scope; rehearsal operation table; parser-neutral facts.
- Proof that will be captured: failing targeted regressions before each fix; gofmt, build, vet, full unit suite; protected golden discrepancies reported without modification.

## Phases
- [ ] 1. failing tests (RED), per fix
- [ ] 2. implementation (GREEN), small commits
- [ ] 3. validation and evidence

## Progress
- Initial repository clean; branch confirmed. No lint-specific spec exists; rehearsal operation table is applicable.

## Decisions / open questions
- Unknown qualification must never imply a new-table exemption.
- Generated constraint names remain unknown rather than reproducing PostgreSQL naming heuristics.

## Friction log
- Item 1: regression failed for both seeded and created indexes, then passed after transferring resolved index rename keys. Rename locking remains unknown.
- Items 3/4: unresolved and duplicate-owner regressions failed on old code; full plan suite passed after deferring owner registration and preserving existing owners.
- Item 5: DROP SCHEMA CASCADE, DROP OWNED and SET SCHEMA regressions failed then passed; full plan suite green. Unmodeled relation effects clear registries, disable subsequent created exemptions and conservatively return no NewTables.
- Item 6: both aliasing regressions and PGA006 missing-warning test failed before the fix; plan/lint suites now pass. Three non-oracle legacy tests now require a confirmed public path or expect the warning.
- Item 7: unqualified DROP/CREATE rename warning failed before the fix; lint suite passes. Unsupported CREATE forms remain excluded and plan unknown status is preserved. PGA010 fixtures untouched.
- Item 2: named table/column CHECK, UNIQUE/PRIMARY KEY and FK constraints failed DROP/VALIDATE regressions before implementation; parser/plan/lint suites pass. Minimal parser-neutral metadata addition; generated names, unresolved creates, IF NOT EXISTS and unsupported forms stay unknown.
