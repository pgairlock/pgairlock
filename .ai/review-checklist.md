# Review checklist

1. **Spec adherence:** every acceptance criterion has a test that would fail without the change; nothing beyond scope.
2. **Correctness:** Postgres lock modes and transaction boundaries are right (`CONCURRENTLY` is never inside a transaction; retries only after rollback).
3. **Verdict integrity:** verdicts derive from observations; missing or failed observations never count as success; LLM output only cites observation IDs.
4. **Authorization:** every endpoint checks team scope (foreign resources → 404) and role; agent tokens cannot approve, apply, or manage tokens, roles or budgets; author ≠ approver.
5. **Injection and secrets:** SQL is parameterized; migration text and comments are treated as data; no DSN or secret in logs, proofs or responses.
6. **Contracts:** schema, API, CLI and MCP changes are additive and documented.
7. **Tests:** deterministic, no sleeps for synchronization where backend state can be observed; integration tests use fresh clones.
8. **Gates:** no gate, invariant or regression fixture weakened.
9. **Simplicity:** no speculative abstractions; errors are propagated, never swallowed.
