# PGA001: Index created without CONCURRENTLY

Squawk-style alias: `require-concurrent-index-creation`

## Why
A plain `CREATE INDEX` takes a SHARE lock on the table for the whole build. Every INSERT, UPDATE and DELETE on the table waits until the index is built.

`ALTER TABLE … ADD CONSTRAINT … UNIQUE` (or `PRIMARY KEY`) without `USING INDEX` is worse: it builds the index under ACCESS EXCLUSIVE, so reads wait too.

## Fix
Use `CREATE INDEX CONCURRENTLY` in a file whose first line is `-- pgairlock:no-transaction`. For a unique constraint or primary key, build the index with `CREATE UNIQUE INDEX CONCURRENTLY` first, then attach it with `ADD CONSTRAINT … UNIQUE USING INDEX …` (`PRIMARY KEY USING INDEX` for a key), which takes ACCESS EXCLUSIVE only briefly (PGA006: set a `lock_timeout`). Tables created earlier in the same file are exempt.

## Suppress
`-- pgairlock:ignore PGA001 reason="…"` on the line before the statement. A directive without a reason is reported as PGA000.

## Examples
Bad: `bad.sql`. Good: `good.sql`.
