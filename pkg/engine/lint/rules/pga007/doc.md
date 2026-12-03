# PGA007: CONCURRENTLY in a transactional file

Squawk-style alias: `ban-concurrent-index-creation-in-transaction`

## Why
`CREATE INDEX CONCURRENTLY` cannot run inside a transaction block (SQLSTATE 25001). A transactional migration file is executed inside `BEGIN … COMMIT`, so the migration fails.

## Fix
Put the statement in its own file whose first line is `-- pgairlock:no-transaction`. With `--from`, the reported fix says how that tool runs it instead (see PGA001).

## Suppress
`-- pgairlock:ignore PGA007 reason="…"` on the line before the statement. A directive without a reason is reported as PGA000.

## Examples
Bad: `bad.sql`. Good: `good.sql`.
