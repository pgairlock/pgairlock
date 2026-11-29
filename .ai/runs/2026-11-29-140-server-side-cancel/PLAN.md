# server-side-cancel: plan
Issue: #140   Spec: .ai/specs/2026-11-28-rehearsal.md (lease step: "the worker cancels its own lab statement")   Branch: fix/server-side-cancel

## Agreement (before any code)
- Goal / who benefits: a cancelled pgx call in the engine (lost lease, SIGINT) stops its statement on the server before the call returns, so nothing a trial or the lease ran can change the clone or the lab afterwards (finding from #178).
- Scope: the engine's connection setup (clone sessions from `rehearse.sessionConfig`, lease connections from `rehearse.labLease`), probes (keep their exact client deadline), audit of rehearse, clone, probe, attack/* and internal/engineadapter.
- Out of scope: lab/cmd/spike (fixed in #178), internal/store, internal/cli.
- Success criteria (checkable): a cancelled migration statement waiting for a lock returns 57014 and never applies; a cancelled lease step leaves the lab connection usable and its statement not applied; a probe built from a server-cancel config keeps its client deadline.
- Sources of truth: pgx v5.13 `pgconn.CancelRequestContextWatcherHandler`, `PgConn.asyncClose`.
- Proof that will be captured: `TestCancelledMigrationStopsOnServer`, `TestCancelledLeaseStepStopsLabStatement`, `TestHungConnectionIsBoundedWithServerCancelConfig` fail on old code, pass on new.

## Phases
- [x] 1. failing tests (RED)
- [x] 2. implementation (GREEN)
- [x] 3. refactor, docs

## Decisions / open questions
- pgx v5.13's default is not "no cancel at all": on a cancelled context the call returns at once, the connection is closed and `asyncClose` sends a cancel request in the background. The statement keeps running until that lands; a lock released in that window lets a cancelled ALTER TABLE commit (reproduced 5/5).
- One central fix: `pgcancel.Server` (cancel request, wait up to `pgcancel.Grace` = 3 s for the server's answer). Past the grace the pgx default applies; the clone's sessions are then ended by `DROP DATABASE … WITH (FORCE)` on every exit path, or by the successor's takeover after a lost lease.
- Probes opt out (`pgcancel.Client`): their client deadline bounds a hung sample (MaxSample) and statement_timeout bounds the statement on the server.
