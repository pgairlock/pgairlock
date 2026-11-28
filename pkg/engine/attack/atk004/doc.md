# ATK-004: rollback

Invariants: `rollback_restores_schema` (observation `schema_diff_statements` = 0) and `rollback_restores_data.<table>` (`table_checksum_before` sha = `table_checksum_after` sha).

## Do
Twin fresh clones from the template: a pristine reference R and a work copy W (`CREATE DATABASE W TEMPLATE R`), both owned by the least-privilege rehearse role. Apply V then U to W, exactly as authored. Compare W with R:
- schema: `pg-schema-diff` plan from W to R over schema `public` (supported object model; column order ignored);
- data: per touched table, the rehearsal checksum definition over the columns present in both;
- column order: `pg_attribute` order per touched table.

## Expect
- Held: empty schema plan and equal data. A column order difference only → held plus a warning (never a color change).
- Broke: U fails (SQLSTATE recorded), the plan is not empty, or data differs.
- Inconclusive: no U file (`no_down_migration`), a statement touching an object outside the comparison model (`COMMENT ON`, domains, types, `GRANT` / `REVOKE`, security labels; listed in `not_checked`), or the comparison fails.

Bad: `bad.sql` (drop a column; a down migration cannot restore its values). Good: `good.sql` (add a column; the down migration drops it).
