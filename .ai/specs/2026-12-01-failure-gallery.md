# Failure gallery: sealed regression cases from public incidents
Status: reviewed (round 1)
Date: 2026-12-01   Issue: #246   Related: #247 #248 #249 #250, E13 #256   Extends: `2026-11-28-attacks-core.md`

## TLDR
Each public Postgres migration incident that pgairlock can reproduce becomes a sealed case under `lab/gallery/<case>/`. A case holds the migration that failed, a corrected migration, a small template recipe and the expected outcome. An integration test fails when pgairlock stops catching the incident or starts flagging the fix. A docs page per case is generated from the case files and from committed proofs. Every fact about the incident comes from the cited postmortem.

## Problem
The attack catalog is argued from first principles and checked on our own fixtures. Users trust a tool more when it catches failures that already happened to someone, and a regression suite built from those failures keeps the catalog honest: a change to an attack that stops catching a known incident must fail CI. Today there is no place for such cases, no runner, and no rule for how we describe someone else's incident.

## Scope / Out of scope
In scope:
- Case layout, case metadata schema and the rules for writing about an incident.
- Runner (integration test) and its assertions.
- Docs page generation and a freshness test.
- Cases that need a replica, WAL archiving or production traffic: a page that says so, no runner entry.

Out of scope:
- New attacks. When a case needs one (for example a blocker holding `SHARE UPDATE EXCLUSIVE`), it is a separate attack story first; the case waits for it.
- Production-scale numbers. Cases run on small templates; pages say so.

## Proposed solution

### Layout
```
lab/gallery/<case>/
  case.yaml          metadata, inputs per variant, expected outcome (schema: schema/gallery-case.v1.json)
  template.sql       deterministic recipe for the case template (schema + rows), run on the lab
  V1__incident.sql   the migration as structured in the incident, rewritten with generic names
  V2__fixed.sql      the corrected migration
  U1__incident.sql   undo for the incident variant, when the case involves a rollback
  U2__fixed.sql      undo for the fixed variant (required whenever U1 exists)
  queries/           previous-version queries for ATK-001, when a variant names them
```
**Gate status.** `lab/regression/**` cannot hold the gallery: the hook refuses every write there, including new files, so neither agents nor the orchestrator could add a case. The gallery gets its own protected root, `lab/gallery/**`, with the same rule as the attack oracle: a file tool may create a case directory that `origin/main` does not have; any change inside an existing case directory, including adding a file, is a gate change. This needs `.claude/hooks/guard.sh` and `scripts/check-gates.sh` (with tests) to learn the new root, so the implementation PR carries the `gate-change` label set by the maintainer.

**Sealed inventory.** `case.yaml` lists every file of the case (`files:`); the runner rejects an unlisted file, and `check-gates.sh` treats an added file in an existing case directory as a change of that case.

**Probe prerequisites.** Every table the migration touches must have an integer-compatible `id` primary key and a sentinel row `id = 0` with required columns filled (the probes read and update it). The runner checks this on the built template before rehearsal and fails with the missing table; the page lists the adaptations made for it.

### `case.yaml`
```yaml
id: railway-2025-10-28            # <slug>-<incident date>
title: Plain index build on a large table
source:
  url: https://…                  # the postmortem; one URL, primary source only
  published: 2025-10-28
  checked: 2026-12-01             # date we read it
summary: >-                       # our words, at most three sentences, only facts the source states
  …
reproduced: [write stall while a non-concurrent index builds]
not_reproduced: [connection pool exhaustion, table size of about 1 billion rows]
template: {name: gallery_railway, rows: 300000}
budget_ms: 200
files: [case.yaml, template.sql, V1__incident.sql, V2__fixed.sql]
incident:
  file: V1__incident.sql
  undo: null                      # U1__incident.sql when the case involves a rollback
  queries: null                   # queries/ when ATK-001 is part of the case
  expect:
    verdict: red
    broke:
      - attack: ATK-005b
        evidence: {kind: write_stall, table: public.big_table, min_margin: 2.0}
    lint: [PGA001]
fixed:
  file: V2__fixed.sql
  undo: null
  queries: null
  expect: {verdict: green}        # the schema allows only green here
reproducible: true                # false: page only, with `why_not` and no migration files
```
`expect.broke` lists attacks that must be `broke`, each with the evidence that ties the break to the incident's failure class: for a stall, the table and a minimum ratio of the measured stall to the budget (`min_margin`); for ATK-001, the query id and SQLSTATE; for a failed migration, the SQLSTATE. An attack that breaks for another reason does not satisfy the case. Other attacks may have any status. `expect.lint` lists rule codes that must be reported; others may appear.

### Runner
`go test -tags integration ./lab/cmd/gallery` (runner code lives outside the protected tree so it can evolve; the cases cannot):
1. Validates every `case.yaml` against the schema; unknown keys fail.
2. Builds the case template from `template.sql`, following the golden template rules: build into a temporary database, check the probe prerequisites, then mark it `datistemplate` and `datallowconn = false` and record the recipe hash in a comment on the database as the last step. A template is reused only when that marker matches; anything else is dropped and rebuilt. Builders are serialized with the lab lease.
3. Lints and rehearses each variant with its own `file`, `undo` and `queries`, the case budget and the case template.
4. Asserts verdict, required `broke` attacks with their evidence, and required lint codes. Absolute numbers are not asserted; `min_margin` is.
5. For timing-based breaks, rehearses the incident variant three times on fresh clones (pass^3, as in the attacks spec); every run must satisfy the expectation. A case that cannot keep its margin on CI stays page-only until it can.
6. Writes the proofs as test artifacts.

CI runs it in the integration job. A case whose template takes more than 60 s to build on CI is too large: reduce `rows` and state the scale on the page.

### Docs page
`scripts/gallery.sh regen` (on the lab) writes `docs/gallery/<case>/proofs/{incident,fixed}.{json,md}` and `docs/gallery/<case>/provenance.json` (commit, recipe hash, hashes of every case file), and generates `docs/site/src/content/docs/gallery/<case>.md` from `case.yaml` and the proofs. The page states the incident in the source's terms, what we reproduced, what we did not, our scale against theirs, the red proof and the green fix. A test regenerates the page from the committed files and fails on any difference. A second test checks that the committed proofs belong to the case: schema-valid, digest intact, manifest inputs (migration and undo bytes, budget, template name) equal to the case files, outcome matching `expect`, and `provenance.json` hashes equal to the current case files.

### Rules for writing about an incident
- Only facts that the cited source states, attributed to it ("according to the incident report …"). No speculation about causes the source does not give, no judgement of the team.
- Numbers about the incident come from the source; numbers about pgairlock come from our proofs; the two are never mixed in one sentence without saying which is which.
- The migration is rewritten with generic table names; it keeps the statement types, order and locking behaviour the source describes.

## Contracts
- New schema `schema/gallery-case.v1.json` (above), with an example per case.
- No change to the proof schema, CLI or MCP.

## Invariants and acceptance criteria
- **G-AC1** Given a case whose incident file is caught today, When an attack or lint rule changes so that a listed `broke` attack is no longer `broke` or a listed rule is no longer reported, Then the gallery test fails naming the case and the missing attack or rule.
- **G-AC2** Given a case, When its fixed file rehearses non-green, Then the gallery test fails.
- **G-AC3** (negative) Given a `case.yaml` with an unknown key, a missing `source.url`, `reproducible: true` without `incident` and `fixed`, an incident `expect` with neither `broke` nor `lint`, a fixed `expect.verdict` other than green, an `undo` on one variant only, or a file in the directory that `files` does not list, Then validation fails.
- **G-AC3b** (negative) Given a template whose touched table has no sentinel row `id = 0`, Then the runner fails before rehearsal naming the table.
- **G-AC3c** Given an incident where the expected attack breaks for an unrelated reason (other table, other SQLSTATE, margin below `min_margin`), Then the case fails.
- **G-AC3d** Given an interrupted template build or a template without the recipe marker, Then the runner rebuilds it and never rehearses on it.
- **G-AC4** Given `reproducible: false`, Then the runner skips the case and the page shows `why_not`; a `reproducible: false` case with migration files fails validation.
- **G-AC5** Given committed proofs and `case.yaml`, When the page is regenerated, Then it equals the committed page; and Given a proof from another case, an older migration or another budget, Then the provenance test fails.
- **G-AC6** (negative) Given an agent session, When it edits a file or adds a file in an existing case directory under `lab/gallery/`, Then the hook blocks it, and CI blocks the PR without `gate-change`; creating a new case directory is allowed.

## Risks and impact
- Flaky timing: attacks that depend on a build window overlapping probes may be `inconclusive` on a fast machine. Mitigation: the case template is sized so the window covers several probe intervals on CI; `inconclusive` is a failure of the case, reported with the observed window.
- CI time: each case adds a template build and two rehearsals. Budget: under 2 minutes per case on CI.
- Reputation: a page that misstates someone's incident. Mitigation: the writing rules, and a reviewer checks every sentence against the source.

## Test plan
| Criterion | Test | Kind |
|---|---|---|
| G-AC1, G-AC2 | `TestGallery/<case>` | integration |
| G-AC1 (RED first) | a temporary case whose `expect.broke` names an attack that holds must fail the runner | unit with a fake rehearse |
| G-AC3, G-AC4 | `TestGalleryCaseSchema` table test | unit |
| G-AC3b, G-AC3d | `TestGalleryTemplate_*` | integration |
| G-AC3c | `TestGalleryEvidence_UnrelatedBreak` | unit with a fake rehearse |
| G-AC5 | `TestGalleryPagesFresh`, `TestGalleryProofProvenance` | unit |
| G-AC6 | `scripts/test-hooks.sh`, `scripts/test-check-gates.sh` cases for `lab/gallery/` (new case allowed, edit and added file blocked) | unit |

## What this does not prove
- That pgairlock would have prevented the incident in production: the case shows the same failure class on a small template under our probe workload.
- Anything about parts of an incident listed in `not_reproduced`.

## Changelog
- 2026-12-01: draft.
- 2026-12-01: round 1 review by the other model family (`reviews/2026-12-01-failure-gallery-round1.md`): own protected root `lab/gallery/`, sealed file inventory, per-variant undo and queries, evidence and margin per expected break, pass^3 for timing cases, probe prerequisites, template build marker, proof provenance.
