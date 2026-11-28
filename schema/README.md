# JSON Schemas (v1)

These files are pgairlock's public contract (JSON Schema draft 2020-12). Go types in `pkg/proof` and `internal/envelope` mirror them; the `schema` Go package embeds them and validates documents (`schema.Validate("proof.v1.json", b)`).

| Schema | What it describes |
|---|---|
| `proof.v1.json` | The **Change Proof**: the change, the trials run on clones, numbered observations, invariants, attacks, the verdict, warnings, what was not checked, AI notes and model runs. Labelled "evidence from this workload on this clone": not a production guarantee. |
| `observation.v1.json` | One numbered measurement (`O-<n>`): type, probe (`read`/`write`), subject, value, whether the value is only a lower bound, timestamps, the sha of the raw samples, and an `error` when the probe failed. |
| `manifest.v1.json` | Every input that decides a rehearsal's outcome: migration files (bytes sha, role, transactional flag), golden schema sha, fixture seed, workload sha, QPS, concurrency, rules and attacks used (id + version), attack parameters, budgets, `server_version_num`, engine version. No clone names, no timestamps. |
| `attack-params.v1.json` | Parameters of one attack: a flat object of snake_case keys with scalar or array-of-scalar values. |
| `change-request.v1.json` | A proposed migration, its author (user or token) and its lifecycle status (`draft` → `linted` → `rehearsed_*` → `approved` / `approved_with_exception` / `rejected` → `deployed`, or `stale`). |
| `envelope.v1.json` | The response shape shared by CLI `--json`, REST and MCP: `ok`, `data`, `error{code,message}`, `next_action`, `recovery[]`, `hints[]`, `diagnostics{request_id,duration_ms}`. |

`examples/` holds valid documents (one red, one amber and one green proof, plus one of each other schema). `examples/invalid/` holds documents that must be rejected, each differing from a valid example in one way. Tests check both directions, and that the stored `verdict` and `proof_digest` of each proof example equal what the code computes.

## Fingerprints

- **Canonical JSON**: object keys sorted, no insignificant whitespace, no HTML escaping, numbers as encoded by Go's `encoding/json`. Lists are always `[]`, never `null`. Attack parameter numbers keep their JSON literal (integers above 2^53 are not rounded).
- **`manifest_sha`** = `sha256:` + hex sha256 of the canonical manifest. Rules and attacks are sorted by id, then version, before hashing; files keep execution order. Any edit to a migration file changes it, which makes an earlier proof `stale`.
- **`proof_digest`** = `sha256:` + hex sha256 of the canonical proof with the `proof_digest` field removed. An approval binds to this value.

## Versioning

Within v1, changes are **additive only**: new optional fields. A new enum value (verdict, status, origin, lock, role) is not additive, because consumers branch on these values. Never remove or rename a field, never make an optional field required, never change a field's meaning or type, and never change how a fingerprint is computed. Anything else is a new major version (`*.v2.json`, `pgairlock.proof/v2`) living next to v1. Changing these files needs a maintainer's agreement first (see `AGENTS.md`).

## Verdict rules

The verdict is computed by code (`proof.ComputeVerdict`) from the observations. A model never decides it, and the stored `verdict` field is re-checked, not trusted.

**Red** when any of these holds:
- the migration did not complete in some trial (`migration_completed: false`);
- a required invariant is `broken`;
- an *applicable* evidence observation exceeds the invariant's `budget_ms`, whatever the stated status says. A lower-bound value counts here only if it already exceeds the budget. An observation applies to a budget invariant `<kind>.<subject>` when its subject matches and, for `read_stall_budget` / `write_stall_budget`, it is a `probe_stall_ms` from the `read` / `write` probe (other budget kinds accept any `*_ms` type). Other evidence is supplementary: allowed, never compared to the budget;
- a supported non-budget invariant fails its predicate over observations of its subject, whatever the stated status says: `no_invalid_index` needs `invalid_indexes_after_repair` = 0, `old_app_queries_ok` needs `old_app_query_errors` = 0, `rows_preserved` needs `row_count_before` = `row_count_after`;
- an attack `broke` a required invariant, or an invariant the proof does not declare.

**Amber** when the proof is not red and any of these holds:
- a required invariant is `unobserved`, has no evidence, cites an observation that does not exist, or has no usable applicable measurement (wrong type, probe or subject);
- a required invariant rests on a lower-bound value that is within budget: the real stall could be longer;
- a stall budget (`*_stall_budget`) has no `budget_ms` (the schema also rejects this), a supported predicate kind has no matching measurement for its subject, or a non-budget kind has no predicate in code (unverified);
- a trial's `observation_ids` cites a missing or ambiguous observation;
- any observation carries an `error`. A failed probe, sampler or connection is never read as a short stall;
- two observations share an id (both are then ignored as ambiguous, whatever their order; `proof.ValidateObservations` names them);
- a statement `requires` an invariant kind, and for some subject in its `subjects` there is no invariant `<kind>.<subject>`, or that invariant is marked optional, or the statement lists no subjects;
- an attack is `inconclusive`, an attack that a statement `requires` was not run, or a `held` attack cites no evidence, a missing observation or a failed one;
- no trial was run, or no required invariant was checked.

**Green** otherwise.

`not_checked` and `warnings` are informational and **never** change the color. Optional (`required: false`) invariants never change it either.

AI notes must cite at least one existing observation id; `proof.ValidateAINotes` rejects anything else and names the offending note.

## Exit codes (CLI)

| Code | Meaning |
|---|---|
| 0 | green / ok |
| 1 | findings / red |
| 2 | usage error |
| 3 | amber |
| 4 | policy refusal |
| 5 | environment error (also any unmapped error code) |
