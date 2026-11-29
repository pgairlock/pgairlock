# Failed sign-in audit and session cookie: plan
Issue: #5   Spec: .ai/specs/2026-11-28-authz.md   Branch: fix/5-signin-audit

## Agreement (before any code)
- Goal / who benefits: operators can audit failed sign-ins; browser users retain secure cookies.
- Scope: T5.2 anonymous session.login denied rows and HTTP audit assertions; T5.1 admin CLI-created user login and HTTP cookie attributes.
- Out of scope: T5.3 idle expiry, other 401 auditing, public contracts, policy/auth packages, dependencies.
- Success criteria (checkable): wrong password and unknown email each write one identical credential-free audit payload; login emits HttpOnly, Secure and SameSite=Strict with InsecureCookies=false.
- Sources of truth: issue #5 task instructions and supplied gap analysis; authz spec for existing audit schema and cookies. The explicit task overrides the spec's no-401-audit rule for failed sign-ins only.
- Proof that will be captured: failing audit regression before implementation; cookie test and deliberate cookie regression check; build, vet, unit tests and local-lab integration tests.

## Phases
- [x] 1. failing tests (RED)
- [x] 2. implementation (GREEN)
- [x] 3. refactor, docs

## Progress
- Scope agreed by the task request; tests preceded implementation.
- RED: TestLogin_FailedAttemptsAudited failed on old code: login audit rows = 0, want 1.
- Cookie regression proof: TestLogin_AdminCLIUserSecureCookie failed with Secure temporarily forced false; mutation restored.
- GREEN: both new HTTP tests passed (5.452s); complete API integration suite passed (10.301s) on the local lab.
- go build ./..., go vet ./..., go test ./... passed.

## Decisions / open questions
- Use a system actor without user identity for every failed sign-in; preserve request correlation only.
- Invoke the real admin CLI from the API harness to avoid the cli → api import cycle.

## Friction log
- API harness tests require the integration tag and the local lab database.
