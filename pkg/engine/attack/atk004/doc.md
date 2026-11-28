# ATK-004: rollback

Invariants: `rollback_restores_schema`, `rollback_restores_data`.

## Do
Fresh clone; snapshot schema and checksums; apply V; apply U; compare with `pg-schema-diff` (supported object model only) and the rehearsal checksum definition.

## Expect
- Held: empty schema plan within the comparison model and equal data. Column order only → held plus a warning.
- Broke: U fails, the plan is not empty, or data differs.
- Inconclusive: no U file (`no_down_migration`), or a touched object outside the comparison model.

## Status in this version
**Stub.** The comparison is not implemented yet; the attack always returns `inconclusive`, so a change that requires ATK-004 is `amber`, never `green`.

Bad: `bad.sql` (drop a column; a down migration cannot restore its values). Good: `good.sql` (add a column; the down migration drops it).
