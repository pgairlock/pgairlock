# Backward compatibility

- **Proof schema** (`schema/proof.v1.json`): additive changes only within v1. Removing or renaming a field requires v2.
  - **Evaluation mode** (issue #280, accepted): proofs may carry `"evaluation": "lock_wait/v1"`, with `probe_lock_wait_ms` and `lab_noise_ms` observations and the lock-wait fields on observations. A proof without `evaluation` is judged by today's rule (`total_latency/v1`): its verdict, reasons, digest and Markdown/SARIF output stay byte-identical (`TestVerdict_FrozenV1Proofs`). A reader older than the field rejects a proof that has it (`additionalProperties: false` in the schema, strict decoding in code) instead of judging lock waits as total latency: intended. Approvals bind to `proof_digest`, which covers the field.
- **CLI**: flags and exit codes are stable once released. Deprecated flags keep working for one minor release.
- **REST API and MCP tools**: additive changes only. Tool and operation names are not renamed.
- **Console state database**: migrations are additive (expand/contract). A column is dropped only after a release in which nothing reads it.
