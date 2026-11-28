# PGA001: Index created without CONCURRENTLY

Squawk-style alias: `require-concurrent-index-creation`

## Why
A plain `CREATE INDEX` takes a SHARE lock on the table for the whole build. Every INSERT, UPDATE and DELETE on the table waits until the index is built.

## Fix
Use `CREATE INDEX CONCURRENTLY` in a file whose first line is `-- pgairlock:no-transaction`. Tables created earlier in the same file are exempt.

## Suppress
`-- pgairlock:ignore PGA001 reason="…"` on the line before the statement. A directive without a reason is reported as PGA000.

## Examples
Bad: `bad.sql`. Good: `good.sql`.
