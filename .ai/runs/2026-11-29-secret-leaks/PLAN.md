# secret-leaks: plan
Issue: #10   Spec: .ai/specs/2026-11-28-authz.md   Branch: test/10-secret-leaks

## Agreement (before any code)
- Goal / who benefits: a DBA can trust that connection DSNs, tokens and the sealing key never surface in what pgairlock shows, logs or ships.
- Scope: one integration test that injects known secrets (lab admin DSN password, lab role passwords, project connection DSN passwords in URL and keyword/value form, sslpassword, API tokens, a user password, PGAIRLOCK_SECRET_KEY) and checks serve logs, API responses, proof.json/Markdown/SARIF, CLI --json output, error paths and the stored state rows.
- Out of scope: key rotation; the browser rendering of the console (it renders the API responses checked here); MCP.
- Success criteria (checkable): `go test -tags integration -run TestSecrets_NeverLeak ./internal/cli` passes; disabling DSN masking makes it fail.
- Sources of truth: issue #10 acceptance criteria; `internal/store/sealer.go` (MaskDSN).
- Proof that will be captured: RED output of the test against a build with URL password masking disabled; GREEN run.

## Phases
- [x] 1. failing tests (RED): mutation RED (masking disabled), no leak in the current code
- [x] 2. implementation (GREEN): no fix needed
- [x] 3. refactor, docs

## Decisions / open questions
- pgconn redacts the password in its parse errors (URL, keyword/value and the password parameter) and pgx never puts it in connect errors; the test pins both.
- A DSN that does not parse is stored sealed and shown as "(DSN not shown: it does not parse)".

## Friction log
- serve logs through slog.Default; the test swaps the default handler to capture them.
