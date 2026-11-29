---
title: How it works
description: Rehearse, attack, prove, approve.
sidebar:
  order: 2
---

## Rehearse

A rehearsal clones the lab template (one clone at a time) and runs two trials, each on its own fresh clone:

- **Performance trial.** A declared synthetic workload runs while dedicated read and write probes hit every table the migration touches every 10 ms. A probe's stall is measured from its scheduled time, so waiting probes cannot hide queued slots. A probe that times out records a lower bound ("≥"); an error is recorded as an error, never as a short stall.
- **Correctness trial.** On a fixed fixture without load, row counts and checksums of every touched table are taken before and after, so lost or changed rows show up.

The migration runs exactly as written: pgairlock never injects `lock_timeout` or rewrites statements. Files whose first line is `-- pgairlock:no-transaction` run statement by statement in autocommit.

## Plan

Each statement is classified by operation and lock, and the plan lists what must be proven for it: for example a plain `CREATE INDEX` takes SHARE (writers wait) and requires the write stall budget and the blocked-writes attack. Statements the planner does not understand can never produce a green proof.

## Attack

Attacks are templates from a registry, each with a bad and a good example. Every attack runs on its own fresh clone and synchronizes on observed backend state. If the conflict it needs did not happen, the attack is **inconclusive**, which makes the proof amber, never green. See the [attack reference](/pgairlock/reference/attacks/atk-001/).

## Prove

The Change Proof records:

- numbered observations (`O-1`, `O-2`, …) with values, timestamps and hashes;
- invariants (`held`, `broken`, `unobserved`) with the observations they rest on;
- attacks with "tried, expected, got" reports;
- warnings and what was **not checked** (neither changes the verdict);
- model notes, which may only cite observations and never decide anything.

The verdict is computed by code: **red** when a required invariant is broken or the migration failed, **amber** when evidence is incomplete, **green** otherwise. The proof has a digest; the manifest hash covers the migration bytes, the template, the workload, budgets and engine version.

## Approve

A DBA approves in the console. Approval is bound to the proof digest, the manifest, the target environment and the expected schema. The author of a change, or the owner of the agent token that proposed it, cannot approve it. Any edit makes the proof and the approval stale. An amber proof can be approved only as an audited exception with a reason, and it stays amber.
