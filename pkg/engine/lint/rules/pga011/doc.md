# PGA011: unsafe NOT NULL changes

Squawk-style alias: `avoid-unsafe-not-null`

## Why
On an existing non-empty table, ADD COLUMN … NOT NULL without DEFAULT fails with "column contains null values". SET NOT NULL takes ACCESS EXCLUSIVE and scans the whole table, blocking reads and writes during the scan, unless PostgreSQL can prove non-nullness from an existing validated CHECK (PG 12+). New tables created unconditionally in the migration are exempt.

## Fix
Add the column nullable (or with a non-null constant default), backfill in batches with separate commits, then ADD CONSTRAINT … CHECK (col IS NOT NULL) NOT VALID. VALIDATE CONSTRAINT scans with SHARE UPDATE EXCLUSIVE, allowing normal reads and writes. In a later short transaction, SET NOT NULL uses that validated check to skip the scan on PG 12+, then drop the check in a separate statement. Keep the check present until SET NOT NULL completes. ACCESS EXCLUSIVE is still required; use a short lock_timeout and retry on lock timeout. A constant default avoids the ADD hazard, but does not make a later SET NOT NULL scan-free by itself.

## Suppress
`-- pgairlock:ignore PGA011 reason="…"` immediately before the statement. The rule conservatively reports every SET NOT NULL on an existing table: it does not prove check implication. Suppress with evidence of the validated check and server version, as in good.sql. A directive without a reason is reported as PGA000.

## Examples
Bad: `bad.sql`. Good: `good.sql` (the batch backfill is an operational step).
