# PGA008: DROP COLUMN or DROP TABLE (one-way)

Squawk-style alias: `ban-drop-column`, `ban-drop-table`

## Why
Dropping a column or a table destroys data and breaks the previous application version, which may still be running during the deploy. The change cannot be rolled back by a down migration without data loss.

## Fix
Stop reading and writing the column or table in the application first, deploy, then drop in a later change. The proof requires ATK-001 (old application queries) and ATK-004 (rollback) or a DBA exception.

## Suppress
`-- pgairlock:ignore PGA008 reason="…"` on the line before the statement. A directive without a reason is reported as PGA000.

## Examples
Bad: `bad.sql`. Good: `good.sql`.
