# PGA009: RENAME of a table or column

Squawk-style alias: `renaming-column`, `renaming-table`

## Why
A rename takes ACCESS EXCLUSIVE and breaks every query of the previous application version that still uses the old name (42703 / 42P01) while both versions run.

## Fix
Add the new column or a view under the new name, migrate readers and writers, then remove the old name in a later change.

## Suppress
`-- pgairlock:ignore PGA009 reason="…"` on the line before the statement. A directive without a reason is reported as PGA000.

## Examples
Bad: `bad.sql`. Good: `good.sql`.
