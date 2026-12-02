# AGENTS.md

pgairlock: a Go tool that rehearses every Postgres migration on a clone, attacks it with a catalog of failure scenarios, and produces a **Change Proof**. A DBA approves on that evidence. Agents may propose migrations. Only proof ships.

## Always
- Read the spec in `.ai/specs/` for your task before writing code. Agree on scope, out-of-scope, success criteria and proof (fill the template `.ai/runs/_template/PLAN.md`) first.
- Read the entries in `.ai/lessons.md` whose paths you touch.
- On a long task, keep `.ai/runs/<dir>/HANDOFF.md` (template `.ai/runs/_template/HANDOFF.md`) current so another session can resume.
- Write the failing test first (RED), then make it pass (GREEN). For a bug fix, the new test must fail on the old code.
- Keep `pkg/` free of HTTP, CLI and LLM SDK imports. Adapters live in `internal/`. Parser and LLM SDKs are imported only inside their adapter packages.
- Every rule and attack is a registry package with a `bad` and a `good` fixture. A rule or attack without both fixtures fails CI.
- Verdicts are computed by code from numbered observations. LLM output may only cite observation IDs. It never decides a verdict.
- Use the shared response envelope (`internal/envelope`) for CLI `--json`, REST and MCP.
- Conventional Commits. One task per branch, one PR, preferably ≤ 400 changed lines.
- Fill the PR template, including the evidence card and the change type.

## Ask first (open an issue with `needs-human` instead of guessing)
- Changing a public contract: `schema/*.json`, the REST API, MCP tool names or CLI flags.
- Adding a dependency that is not in the spec.
- Changing approval rules, token scopes, or anything in `internal/policy` or `internal/auth`.

## Never
- Never edit the protected oracle to make a check pass: all of `lab/regression/**`; under `pkg/engine/attack/**`, files named `invariant*`, `decide.go`, `bad.sql`, `good.sql`, `doc.md`, and anything under `testdata/` at any depth; under `pkg/engine/lint/rules/**`, `bad.sql` and `good.sql`. A hook blocks these; implementation, adversary code and `decide_test.go` remain editable. A new gate file that `origin/main` does not have (a new attack or rule package) may be created with the Write tool, except under `lab/regression/` or `testdata/`; changing an existing one needs an issue labelled `needs-human`.
- Never change an existing failure-gallery case: `lab/gallery/**` is protected the same way. The Write tool may create files only inside a case directory `lab/gallery/<case>/` that `origin/main` does not have; editing or adding a file in an existing case, or writing directly under `lab/gallery/`, needs `needs-human`.
- Never add approve or apply capabilities to MCP or to agent tokens.
- Never connect to a database other than the local lab (`127.0.0.1:55432`) or CI services.
  In tests, take the DSN from `PGAIRLOCK_TEST_DSN` and only check that the host is loopback (`127.0.0.1`, `localhost`, `::1`); never hard-code port 55432 (CI uses `localhost:5432`).
- Never commit secrets, internal references or anything outside the project's scope. The private-check gate blocks this.
- Never merge your own PR.

## Validation commands
```
go build ./...            # build
go vet ./...              # vet
go test ./...             # unit tests (no database)
PGAIRLOCK_TEST_DSN=postgres://postgres:lab@127.0.0.1:55432/postgres?sslmode=disable go test -tags integration ./...
scripts/check-private.sh  # private-reference gate
scripts/test-hooks.sh     # agent hook tests
scripts/check-agents.sh   # AGENTS.md size and router paths
```

## Task router
| Task | Read | Skip |
|---|---|---|
| Lint rule | `.ai/specs/*lint*`, `pkg/engine/lint/` | `web/` |
| Attack scenario | `.ai/specs/*attack*`, `pkg/engine/attack/` (implementation editable; oracle protected as above) | `web/` |
| Rehearsal / measurement | `.ai/specs/*rehears*`, `pkg/engine/{clone,probe,rehearse}/` | `web/` |
| Proof contract | `schema/`, `pkg/proof/` | `web/` |
| API / auth / policy | `.ai/specs/*approv*`, `.ai/specs/*authz*`, `internal/{api,auth,policy}/` | `pkg/engine/` |
| Console UI | `docs/design-system.md`, `web/` | `pkg/engine/` |
| MCP / CLI | `internal/{mcp,cli,envelope}/` | `web/` |
| CI / release | `.github/`, `scripts/` | — |
| Security | `security-notes.md`, `.ai/security-checklist.md` | — |
