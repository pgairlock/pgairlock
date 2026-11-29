# ATK-001 rehearsal coverage: plan
Issue: #22, #17   Spec: .ai/specs/2026-11-28-attacks-core.md, .ai/specs/2026-11-28-rehearsal.md   Branch: test/22-atk001-rehearse

## Agreement (before any code)
- Goal / who benefits: give maintainers integration evidence for clone timing and old application compatibility.
- Scope: T17.4, T22.2, T22.3; two new integration test files and the NOT NULL acceptance criterion.
- Out of scope: protected oracle files (including atk001/doc.md), existing rehearsal integration test file, public contracts, unrelated engine changes, push/merge.
- Success criteria (checkable): positive clone_created_ms tied to trial clone names; q001 rename breaks with 42703; default-preserving addition holds; a successful migration breaks q003 with 23502 if reproducible, otherwise explicitly documented inconclusive per maintainer decision.
- Sources of truth: task instructions and the rehearsal/core attacks specs; actual lab/queries/v1 catalog.
- Proof that will be captured: failing mutation checks for existing behavior, restored passing integration tests, build, integration vet, unit tests and repository gates. Unique change IDs; only the local lab, cleanup by engine ownership.

## Phases
- [x] 1. failing tests (RED)
- [x] 2. implementation (GREEN)
- [x] 3. refactor, docs

## Progress
- 2026-11-29: read instructions/specs and existing implementation; behavior already implemented, so RED will use temporary implementation mutations, restored before commit.

## Decisions / open questions
- The explicit protected-oracle prohibition takes precedence over the task file list; update the spec only, never atk001/doc.md.
- Include SET NOT NULL after ADD COLUMN DEFAULT to require the catalog ATK-001 run in both default-preserving and default-dropping cases.

## Friction log
- Plain ADD COLUMN DEFAULT does not schedule ATK-001; SET NOT NULL supplies the required old-INSERT check without changing its compatible behavior.

- 2026-11-29: new integration cases pass on the local lab: q001/42703, q003/23502, default held, positive clone observations. No engine bug found.
- 2026-11-29: RED via Go overlays (no repository implementation edits): forcing broke to held fails both negative cases; removing clone_created_ms fails both trial assertions. GREEN without overlays passes all new tests.
- 2026-11-29: gofmt, go build ./..., go vet -tags integration ./..., private-reference gate, hook tests and AGENTS checks passed. Unit suite initially blocked on sandbox mock-server sockets; rerun with socket access.
- 2026-11-29: full go test ./... passed with localhost socket access.
