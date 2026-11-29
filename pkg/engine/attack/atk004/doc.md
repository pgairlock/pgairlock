# ATK-004: rollback

Invariants: `rollback_restores_schema` (observation `schema_diff_objects` = 0) and `rollback_restores_data.<table>` (`rollback_checksum_reference` sha = `rollback_checksum_restored` sha).

## Do
Twin fresh clones from the template: a pristine reference R and a work copy W (`CREATE DATABASE W TEMPLATE R`), both owned by the least-privilege rehearse role. Apply V then U to W, exactly as authored. Compare W with R:
- schema: a catalog snapshot of each clone in the supported model below, compared by stable identity (object names), giving a structured diff (`missing`, `extra`, `changed` with both definitions);
- data: per touched table, the rehearsal checksum definition over the columns present in both;
- column order: `pg_attribute` order per touched table (not part of the schema diff).

## Supported comparison model (published)
Object identities are `<kind>:<schema>.<name>[.<sub-object>]`; system schemas are excluded.

| Kind | Compared |
|---|---|
| `schema` | existence |
| `table` | kind (table, partitioned, foreign), persistence, row-level security enabled and forced |
| `column` | type with modifiers, nullability, default expression text, identity, generated, collation when it differs from the type default (not position) |
| `constraint` | PRIMARY KEY, UNIQUE, CHECK, FOREIGN KEY, EXCLUDE: type, NOT VALID state, `pg_get_constraintdef` |
| `index` | `pg_get_indexdef`, validity |
| `sequence` | type, start, increment, min, max, cycle (not the current value) |
| `view` | views and materialized views: kind, `pg_get_viewdef` |
| `trigger` | user triggers: `pg_get_triggerdef` |
| `enum` | labels in order |
| `policy` | row-level security policies: permissive, command, roles, USING and WITH CHECK |

**Not supported** (listed in `not_checked`, never compared): comments, grants and other privileges, security labels, domains, composite and other non-enum types, functions, procedures, aggregates, operators, extensions, rules, publications, subscriptions, ownership, storage parameters, statistics. A V or U statement that touches one of them makes the attack inconclusive.

## Expect
- Held: empty schema diff and equal data. A column order difference only → held plus a warning (never a color change).
- Broke: U fails (SQLSTATE recorded), the diff is not empty, or data differs.
- Inconclusive: no U file (`no_down_migration`), a statement touching an object outside the model, or the snapshot fails.

Bad: `bad.sql` (drop a column; a down migration cannot restore its values). Good: `good.sql` (add a column; the down migration drops it).
