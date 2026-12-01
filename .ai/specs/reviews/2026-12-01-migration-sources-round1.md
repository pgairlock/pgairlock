# Review: migration sources, round 1
Date: 2026-12-01   Reviewer: independent reviewer (other model family)   Spec: `2026-12-01-migration-sources.md`   Issue: #238

| # | Finding | Severity | Decision | Resolution |
|---|---|---|---|---|
| 1 | Implicit multi-statement batches were equated with explicit transactions; execute-call boundaries were lost (a lone `CREATE INDEX CONCURRENTLY` in a pre-7.4 Prisma file succeeds). | high | accepted | Script model separates segments (transaction scope) from batches (one simple-protocol call each). M-AC2, M-AC2b. |
| 2 | Unreproducible semantics could still give a green proof: "not checked" and warnings never change the verdict; the Prisma fallback heuristic was untestable. | high | accepted | Reject by default; user declarations add a required `source_semantics_declared` invariant (amber at best). Prisma support boundary defined by constructs. M-AC6, M-AC6b. |
| 3 | Django `sqlmigrate` omits per-operation atomic wrappers inside non-atomic migrations. | high | accepted | Non-atomic Django migrations rejected in this version. |
| 4 | MikroORM literal extraction did not establish complete execution (`this.execute`, logic, runner SQL, global options). | high | accepted | Strict class grammar; runner `set names` / `session_replication_role` and savepoints reproduced; options from a literal config or declared flags. |
| 5 | Drizzle `neon-http` runs without a transaction; tool version alone does not fix semantics. | high | accepted | Driver recorded from `package.json`; only `node-postgres` and `postgres-js`. |
| 6 | One `transactional` boolean cannot describe mixed files; adding `source` breaks old validators. | high | accepted | Scripts write v2 manifest and proof; single files stay v1 byte-for-byte; verdict rules read segment and batch per statement in v2. |
| 7 | Manifest did not bind effective execution inputs (placeholders, config, boundaries). | high | accepted | `script_sha` over the canonical effective script, config and declarations; M-AC9b mutation table. |
| 8 | Pending selection undefined for Django and Alembic graphs; unfinished Prisma rows ignored. | high | accepted | Django and Alembic: the export defines the set, `--pending history` rejected; Prisma unfinished rows block. |
| 9 | Reading history from the template contradicts `ALLOW_CONNECTIONS false`. | high | accepted | History read on a disposable clone under the lease. M-AC8. |
| 10 | Flyway precedence of `executeInTransaction`, mixed groups undefined. | medium | accepted | Decision matrix; M-AC3 covers each branch. |
| 11 | Alembic bookkeeping SQL: keep or strip was undecided. | medium | accepted | Kept and executed as `issuer: tool`, excluded from lint findings. |
| 12 | M-AC4 used a whole-run tool; M-AC9 compared live proofs with timestamps. | medium | accepted | Separate tests across a `COMMIT` and within a segment; v1 compatibility against frozen fixtures with deterministic observations. |
