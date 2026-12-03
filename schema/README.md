# JSON Schemas (v1, and v2 of the manifest and the proof)

These files are pgairlock's public contract (JSON Schema draft 2020-12). Go types in `pkg/proof` and `internal/envelope` mirror them; the `schema` Go package embeds them and validates documents (`schema.Validate("proof.v1.json", b)`).

| Schema | What it describes |
|---|---|
| `proof.v1.json` | The **Change Proof**: the change, the trials run on clones, numbered observations, invariants, attacks, the verdict, warnings, what was not checked, AI notes and model runs. Labelled "evidence from this workload on this clone": not a production guarantee. |
| `observation.v1.json` | One numbered measurement (`O-<n>`): type, probe (`read`/`write`), subject, value (kept as its JSON literal, exact above 2^53), whether the value is only a lower bound, timestamps, the sha of the raw samples, and an `error` when the probe failed. |
| `manifest.v1.json` | Every input that decides a rehearsal's outcome: migration files (bytes sha, role, transactional flag), golden schema sha, fixture seed, workload sha, QPS, concurrency, rules and attacks used (id + version), attack parameters, budgets, `server_version_num`, engine version, and the declared `expected_transformations` (omitted when none). No clone names, no timestamps. |
| `manifest.v2.json`, `proof.v2.json` | The manifest and the proof of an **execution script** read from a migration tool's layout (`--from <tool>`, spec `2026-12-01-migration-sources`). A single pgairlock file keeps writing v1, byte for byte. v2 replaces `files` with `source` (tool, version and where it came from, resolved semantic `config`, files read with sha256, `pending` migration ids, `facts`), `segments` (each `tx` or not, `savepoints`, batches with `issuer` and the sha of the text sent, statements with their number and origin `path`, `line`, `migration`) and `script_sha`. Everything else is the v1 definition, by reference. |
| `attack-params.v1.json` | Parameters of one attack: a flat object of snake_case keys with scalar or array-of-scalar values. |
| `change-request.v1.json` | A proposed migration, its author (user or token) and its lifecycle status (`draft` → `linted` → `rehearsed_*` → `approved` / `approved_with_exception` / `rejected` → `deployed`, or `stale`), and its optional declared `expected_transformations` (`row_count_delta`, `column_changed`, `column_dropped`). |
| `plan.v1.json` | The data inside `pgairlock plan --json`: file, transaction mode, statements (operation, lock, subjects, requirements, unknown flag, SQL), and findings. Compound operations use `+`; no modeled lock is `""`. The CLI does not expose the engine one-way marker or per-statement unknown reasons. |
| `envelope.v1.json` | The response shape shared by CLI `--json`, REST and MCP: `ok`, `data`, `error{code,message}`, `next_action`, `recovery[]`, `hints[]`, `diagnostics{request_id,duration_ms}`. |

`examples/` holds valid documents (one red, one amber and one green proof, plus one of each other schema). `examples/invalid/` holds documents that must be rejected, each differing from a valid example in one way. Tests check both directions, and that the stored `verdict` and `proof_digest` of each proof example equal what the code computes.

## Fingerprints

- **Canonical JSON**: object keys sorted, no insignificant whitespace, no HTML escaping, numbers as encoded by Go's `encoding/json`. Lists are always `[]`, never `null`. Attack parameter numbers, observation values, `offered_qps`, `completed_qps` and `cost_usd` keep their JSON literal (integers above 2^53 are not rounded); observation values are compared exactly.
- **`manifest_sha`** = `sha256:` + hex sha256 of the canonical manifest. Rules and attacks are sorted by id, then version, before hashing; files keep execution order. Any edit to a migration file changes it, which makes an earlier proof `stale`.
- **`script_sha`** (v2) = `sha256:` + hex sha256 of the canonical JSON of `{segments, tool, tool_version, driver, config, facts}`: the resolved SQL of every batch (by its sha), order, segment and batch boundaries, issuers, savepoint modes, statement origins, `source.config` and every fact or declaration. A bound rehearsal recomputes it from the migrations before anything runs and refuses a mismatch (and a v1 manifest for a script, or a v2 manifest for a file).
- **`proof_digest`** = `sha256:` + hex sha256 of the canonical proof with the `proof_digest` field removed. An approval binds to this value.

## Versioning

Within v1, changes are **additive only**: new optional fields. A new enum value (verdict, status, origin, lock, role) is not additive, because consumers branch on these values. Never remove or rename a field, never make an optional field required, never change a field's meaning or type, and never change how a fingerprint is computed. Anything else is a new major version (`*.v2.json`, `pgairlock.proof/v2`) living next to v1. `manifest.v2.json` and `proof.v2.json` are such versions: they `$ref` the v1 definitions they keep, so v1 files and v1 output stay unchanged; readers of this version accept both (`schema.ProofSchemaFor`), an older reader rejects v2 by its `schema` constant (intended). Changing these files needs a maintainer's agreement first (see `AGENTS.md`).

## Verdict rules

The verdict is computed by code (`proof.ComputeVerdict`) from the observations. A model never decides it, and the stored `verdict` field is re-checked, not trusted.

**Red** when any of these holds:
- the migration did not complete in some trial (`migration_completed: false`);
- a trial's `migration_completed` contradicts its migration outcome observations: `true` while `migration_statements_executed` ≠ `migration_statements_planned` or `migration_final_sqlstate` (its subject) is not `00000`, or `false` while all planned statements executed with `00000`;
- a required invariant is `broken`;
- an *applicable* observation exceeds a required invariant's `budget_ms`, whatever the stated status says and **whether or not the invariant cites it**: every usable `probe_stall_ms` of the matching probe and subject in the proof counts (also one listed in no trial, and every copy of a duplicated id), so leaving an unfavourable measurement out of the evidence cannot make a budget hold. A lower-bound value counts here only if it already exceeds the budget. Stall budgets compare only to `probe_stall_ms` of the matching probe and subject: `read_stall_budget.<subject>` to the `read` probe, `write_stall_budget.<subject>` to the `write` probe. Other evidence is supplementary: allowed, never compared to the budget. Invariants are dispatched by kind only: `budget_ms` is allowed only on `*_stall_budget` kinds (the schema rejects it elsewhere, and code ignores it there);
- a supported non-budget invariant fails its predicate over observations of its subject, whatever the stated status says, and **whether or not the invariant cites them**: every usable observation of the predicate's types for the subject counts, as for stall budgets (also one listed in no trial, and every copy of a duplicated id). Uncited observations can only add a contradiction or a lower bound; they never replace evidence the invariant failed to cite (that stays amber). The predicates: `no_invalid_index` needs `invalid_indexes_after_repair` = 0 and, when present, `invalid_indexes_after_rerun` = 0 (a re-run of the file after a cancelled `CREATE INDEX CONCURRENTLY IF NOT EXISTS`), `old_app_queries_ok` needs `old_app_query_errors` = 0, `rows_preserved` needs `row_count_before` = `row_count_after`, or, when the table has one cited declared delta (`declared_rows_added` / `declared_rows_removed`, from a `row_count_delta` declaration), exactly `row_count_before` + added − removed = `row_count_after` (an uncited declaration never excuses a difference; two declarations are amber), `data_preserved` needs every `table_checksum_before` sha to equal every `table_checksum_after` sha (correctness trial), `rollback_restores_data` needs every `rollback_checksum_reference` sha to equal every `rollback_checksum_restored` sha (ATK-004: reference clone and work clone after V then U; separate types, so neither comparison is judged against the other's checksums, which may cover different columns). A lower-bound count `v` means "at least `v`": `rows_preserved` is red as soon as the counts cannot be equal (before ≥ 1000, after 999), amber while they could be;
- an attack `broke` a required invariant, an invariant the proof does not declare, or any invariant when a statement `requires` the attack (a required attack that broke is a failed requirement, whatever the invariant's `required` flag). A self-reported break stays red even if its evidence is missing (fail closed); the evidence gaps and the result of the invariant's check on that evidence are reported too (`Evaluate` returns a red proof's red reasons followed by its amber gaps);
- a `held` attack's evidence, or any applicable observation it does not cite, fails the predicate (or the declared budget) of the invariant the attack names, when that invariant is required or not declared;
- a trial reports `migration_completed: true` together with a `migration_error` (contradictory; the schema also rejects it);
- a `*_concurrently` statement that PostgreSQL refuses inside a transaction block (`create_index_concurrently`, `drop_index_concurrently`, `reindex_concurrently`, `detach_partition_concurrently`, and any unknown `*_concurrently` form, fail closed) runs in a `transactional` file (`statements[].file`), or names a repeated file name of which any copy is `transactional`. `refresh_materialized_view_concurrently` is allowed in a transaction block. JSON Schema cannot cross-reference files, so only code checks this;
- in a v2 proof, such a `*_concurrently` statement runs in a `tx` segment, or in a batch of several statements outside one (the implicit transaction of one simple-protocol call): judged on `change.segments`, which v2 has instead of `transactional` files;
- a required `tool_runner_completes.<fact>@<migration>` invariant has a `tool_runner_hang` observation of its subject, cited or not: the tool's runner is known never to finish that migration. Flyway (`postgresql.transactional.lock=true`, the default) with `CREATE INDEX CONCURRENTLY` or `REINDEX … CONCURRENTLY` in a non-transactional migration, verified with Flyway 13.13.0; the reason names the fix `flyway.postgresql.transactional.lock=false`;
- a known concurrent statement declares a lock other than the strongest one it takes: `EXCLUSIVE` for `refresh_materialized_view_concurrently`, `ACCESS EXCLUSIVE` for `detach_partition_concurrently` (on the partition; the parent gets `SHARE UPDATE EXCLUSIVE`), `SHARE UPDATE EXCLUSIVE` for the others.

**Amber** when the proof is not red and any of these holds:
- a required invariant is `unobserved`, has no evidence, cites an observation that does not exist, or cites no usable applicable measurement (wrong type, probe or subject). An invariant without evidence is still checked against the applicable measurements in the proof: a contradicting one makes it red, and both reasons are reported;
- cited evidence has a value that is negative or not a JSON number (e.g. NaN): counts and durations are never negative, so such a value is unusable, never "zero" or "within budget". Values compare exactly on their decimal literal, whatever the exponent: `1e999999999` ms is over every budget and is a nonzero count (red), `1e-1000` is a nonzero count;
- a required invariant rests on a lower-bound value that is within budget, cited or not: the real stall could be longer;
- a stall budget (`*_stall_budget`) has no `budget_ms` (the schema also rejects this), a `*_stall_budget` kind other than `read_stall_budget` / `write_stall_budget` has no probe in code, a supported predicate kind has no matching measurement for its subject, or a non-budget kind has no predicate in code (unverified);
- a trial's `observation_ids` cites a missing or ambiguous observation;
- a trial does not cite exactly one usable `migration_statements_planned`, `migration_statements_executed` and `migration_final_sqlstate` observation (missing, repeated, failed, lower-bound or non-numeric): its `migration_completed` cannot be verified;
- any observation carries an `error`. A failed probe, sampler or connection is never read as a short stall;
- any observation in the proof, cited or not (for example only listed in a trial's `observation_ids`), has no value, or a value that is negative or not a JSON number;
- two observations share an id (both are then ignored as ambiguous, whatever their order; `proof.ValidateObservations` names them);
- two invariants share an id: each copy is still evaluated, but neither is used for lookups (statement coverage, an attack's budget), whatever their order;
- two files share a name (`change.files[].name` must be unique);
- a statement `requires` an invariant kind, and for some subject in its `subjects` there is no invariant `<kind>.<subject>`, or that invariant is marked optional, or the statement lists no subjects (the schema also requires at least one);
- a statement requires `statement_understood`: the engine did not understand it (`operation: unknown`). No evidence satisfies this kind: undeclared it is unchecked, and a declared `statement_understood.<subject>` has a kind code cannot verify. Additive in v1: older proofs never contain it;
- an attack is `inconclusive`, an attack that a statement `requires` was not run, or a `held` attack cites no evidence (it is still checked against the applicable measurements, so a recorded contradiction makes it red), a missing, failed or unusable observation, or evidence that does not measure the invariant it names (unrelated type, wrong subject). A contradiction on an invariant declared optional is amber, not red, unless a statement requires the attack;
- a `broke` attack on an optional invariant that no statement requires. A broken attack is **never green**: its evidence must be present and usable and is run through the named invariant's check (predicate, or the declared budget). Evidence that confirms the break, contradicts it (the check holds), or does not measure the invariant (wrong type, probe or subject) is reported, and the proof is at least amber. A `broke` attack that cites no evidence, or a missing, failed or unusable observation, is amber for the same reason;
- a statement names no file, or a file that is not in `change.files`;
- a `*_concurrently` statement declares lock `UNKNOWN`, or its form is not known to code (its lock is unverified);
- no trial was run, or no required invariant was checked;
- (v2) a source fact: a `declared` fact's required `source_semantics_declared.<subject>` invariant and an `unreproduced` fact's `source_semantics_unreproduced.<subject>` are never verified, whatever their status; a fact not covered by a required invariant of a kind its kind allows, or a fact of an unknown kind, is amber too (`<subject>` is the fact name, then `@` and the migration id when it applies to one). Each fact has a `source_fact` observation;
- (v2) a statement does not appear exactly once in `change.segments`, or names a file other than the origin path the script runs it from; the proof has no `source`.

**Green** otherwise.

### Evaluation mode of stall budgets

The rules above for `read_stall_budget` / `write_stall_budget` are the `total_latency/v1` evaluation, which applies when a proof has no `evaluation` field (every proof written before the field existed) or states `"evaluation": "total_latency/v1"`. A writer may state `"evaluation": "lock_wait/v1"` instead (spec `2026-12-01-lock-attributed-stalls`, issue #280). The field is covered by `proof_digest`, and code never infers the mode from the evidence present. Under `lock_wait/v1`, everywhere stall observations are read (invariants, held and broke attacks that name a stall budget, uncited evidence, statement lock coverage):
- the budget is judged on `probe_lock_wait_ms` of the matching probe and subject, the longest single heavyweight-lock wait of a probe sample (`lower_bound_ms` ≤ wait ≤ `upper_bound_ms`; `value` repeats `lower_bound_ms`). **Red** when any lower bound, cited or not, exceeds the budget, also with incomplete coverage or on an observation that carries an `error` (a proven break is never undone);
- **held** only when every applicable lock-wait observation has `upper_bound_ms` within the budget, and the probe series has no error or gap (the amber rules above). With `coverage: incomplete` the writer sets `upper_bound_ms` to the sample's total latency, which a lock wait never exceeds, so held is still proven when it is within the budget. Otherwise **amber**: an upper bound over the budget with the lower bound within it (with incomplete coverage, the reason is reported), a failed sampler, unusable or inconsistent bounds, or a stall invariant that cites no `probe_lock_wait_ms` (the schema also refuses a `lock_wait/v1` proof with a stall budget and no `probe_lock_wait_ms` at all);
- `probe_stall_ms` (longest total latency) is shown, not budgeted. A timed-out sample (`lower_bound: true`) is amber unless a lock wait over the budget is proven (revised R-AC8): elapsed statement time is never lock time. Total latency over the budget without a lock wait over it is a warning (`proof.StallWarnings`, with the `lab_noise_ms` p99 of the warm-up window), never a verdict change;
- a statement whose lock blocks reads or writes needs a usable `probe_lock_wait_ms` series of the blocked probe on the table (instead of `probe_stall_ms`).

An unknown `evaluation` value is amber (the schema also rejects it).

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
