# Change classification and one-way statements: plan
Issue: #16, #20   Spec: .ai/specs/2026-11-28-rehearsal.md, .ai/specs/2026-11-28-attacks-core.md   Branch: feat/20-change-class

## Agreement (before any code)
- Goal / who benefits: expose deterministic compatibility information to proof readers.
- Scope: plan one_way marker; proof change.class and statement.one_way; schema, generated types, examples and copies.
- Out of scope: verdict changes, approval policy, protected oracles, workflow changes.
- Success criteria: index/nullable column/table additions expand; rename/drop column/drop table/type changes one_way even with undo; removable indexes/constraints contract only with matching recreation in down plan; mixed plans use the most conservative class.
- Sources of truth: rehearsal operation table and maintainer definitions in task.
- Proof: failing table tests first, build/vet/unit tests, relevant lab integration tests, console schema sync/type checks.

## Phases
- [x] 1. failing tests (RED)
- [x] 2. implementation (GREEN)
- [x] 3. refactor, docs

## Decisions / open questions
- one_way is a boolean marker for the four specified operation families, including mixed ALTER commands and unresolved statements with a recognized operation.
- class is informational structural analysis, not proof of rollback success (ATK-004 remains responsible). Unknown/unsupported or restrictive operations conservatively classify one_way; SET/transaction wrappers are neutral. Empty plans classify one_way.
- contract requires every removed index/constraint name to be recreated in a fully understood down plan; this does not assert definition or data equality.

## Progress
- Scope authorized by maintainer task, including public contract changes.

- RED: new plan table tests failed against the old API; additional edge tests failed for index rename and wrong-table recreation before their fixes.
- GREEN: plan/proof tests and the three-case lab integration test pass. Build and integration-tagged vet pass. Full unit suite has only expected protected digest golden failures (see PR.md).
- Console: schema sync and type generation completed; typecheck and 12 sync/parity tests pass. Existing parity summaries remain correct because verdicts, attacks and measurements do not change.
- Private-reference, hook and AGENTS gates pass. Protected oracle files and workflows remain untouched.

## Friction log
- Sandbox required a temporary Go build cache and approved cache/network access for validation.
- Generated API types already had unrelated drift; retained only the two generated proof-field additions.
