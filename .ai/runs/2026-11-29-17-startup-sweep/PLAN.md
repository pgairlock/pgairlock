# Startup sweep: plan
Issue: #17 (T17.1, T17.3)   Spec: .ai/specs/2026-11-28-rehearsal.md   Branch: fix/17-startup-sweep

## Agreement (before any code)
- Goal / who benefits: clones a crashed run recorded in the lease table do not fill the lab disk; operators do not drop them by hand.
- Scope: wire `clone.Sweep` (through `rehearse.Sweep`, same lease row as rehearsals) into `serve` startup and before the lease in `rehearse`/`prove` (and the local MCP backend, which shares `runRehearsal`); extend `TestRefusesNonTemplate` with sessions held on refused sources.
- Out of scope: T17.2 (rehearsal exit-path test), T17.4 (`clone_created_ms` in a proof), any change to the lease protocol or to the leftover check.
- Success criteria (checkable): serve starts and the recorded, abandoned clone is gone while an unrecorded `pgairlock_clone_*` database is kept; a session on `postgres` and on a non-template user database survives a refused clone request (both clone paths).
- Sources of truth: issue #17 gap analysis; rehearsal spec, "Lease" and step 5 (startup sweep, only recorded names with the clone prefix).
- Proof that will be captured: RED output in the commit message; targeted and package integration runs; build, vet, unit suite, repository gates.

## Phases
- [x] 1. failing tests (RED)
- [x] 2. implementation (GREEN)
- [x] 3. refactor, docs

## Progress
- RED: `TestServe_SweepsAbandonedCloneAtStartup` failed: "serve started without dropping the recorded, abandoned clone".
- T17.3 extension passes on the current code (coverage for an existing invariant, not a bug).
- GREEN: `rehearse.Sweep` + `Engine.SweepClones`; serve and `runRehearsal` call it; integration packages clone, rehearse, cli, engineadapter pass.
- Review (#126, Codex P2): a lab that accepts and hangs blocked serve. RED: `TestServe_StartsWhenLabHangs` (serve did not listen within 10 s) and `TestConnectLab_TimesOutOnHungLab` (test timed out). GREEN: serve bounds the sweep (15 s), `ConnectLab` defaults `connect_timeout` to 10 s.

## Decisions / open questions
- The sweep uses the rehearsal lease row (`host:port`), so it drops exactly what the takeover would: name with the clone prefix and matching OID.
- The sweep waits at most `2 × SweepWait` (10 s); a busy lease is reported, not fatal (the live holder's successor sweeps).
- serve reports a failed sweep on stderr and keeps starting: the console works without a lab and each rehearsal's takeover drops the same records. `rehearse`/`prove` fail on a sweep error other than a busy lease.

## Friction log
- none
