## What and why
T12.5 of #12: change requests now persist optional expected transformations, return them in reads and lists, bind them into idempotency hashes, and feed them into rehearsal options and current manifests. Draft PATCH can replace or clear declarations under the existing author/version/draft restrictions. Invalid declarations use the proof validator and return 422 field errors. Migration 00009 and generated OpenAPI accompany the change; the change-request schema already supports these declarations.

Spec: `.ai/specs/2026-11-28-rehearsal.md`

## Change type
- [x] expand: extends an existing block

## Evidence card
| Field | Value |
|---|---|
| Requirement / acceptance criterion | T12.5: persist and propagate declared transformations |
| Environment (PG version, fixture, seed) | Local lab at 127.0.0.1:55432; isolated API/store test fixtures |
| How it was checked | TestChangeTransformations, TestChangeTransformationsInvalid, TestOptionsTransformations, TestCurrentManifestUsesStoredTransformations; build, integration-tagged vet, full unit suite, API/store integration suites, repository gates |
| Expected | Round-trip, replay, clear, 422 field errors; exact adapter declarations; stored declarations authoritative in manifest |
| Actual | Passed |
| RED before GREEN | API round-trip rejected the new property; adapter options omitted declarations |
| What this does NOT prove | Correctness of transformation execution in the real rehearsal engine; rehearsal internals were untouched |

## Merge danger
Declarations affect proof inputs. Current-manifest recomputation uses stored declarations and rejects proofs with different declarations. PATCH retains existing restrictions against editing a change that has ever had a proof. The maintainer approved this additive REST contract; no CLI flag or schema changes were required.

## Checklist
- [x] Spec followed; existing proof validator also supports column_dropped declarations (execution support remains unchanged).
- [x] API and adapter tests added first; unit and requested integration tests pass locally.
- [x] No gate, invariant or regression fixture weakened.
- [x] Approved public contract addition listed above; OpenAPI updated.
- UI change: n.a.
