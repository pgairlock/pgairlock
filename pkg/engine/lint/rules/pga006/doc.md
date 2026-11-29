# PGA006: Missing lock_timeout before a blocking lock

Squawk-style alias: `require-timeout-settings`

## Why
A statement that needs ACCESS EXCLUSIVE, SHARE or SHARE ROW EXCLUSIVE (`ADD … FOREIGN KEY`, also `NOT VALID`, on both tables) on an existing table queues behind any long transaction on that table, and every later query queues behind it (a lock convoy). Without `lock_timeout` the convoy lasts as long as the longest transaction. Tables created earlier in the same file are exempt: nothing else uses them yet.

## Fix
Run `SET lock_timeout = '…'` (or `SET LOCAL`) earlier in the same file and retry on SQLSTATE 55P03. Keep the value below the table's read/write stall budget, for example `'100ms'` with the default 200 ms budget: while the statement waits for its lock, every query queued behind it waits too, so a long reader (ATK-005a) turns the whole `lock_timeout` into a stall. A larger value such as `'2s'` is fine only for statements that block neither reads nor writes, such as `CREATE INDEX CONCURRENTLY` (SHARE UPDATE EXCLUSIVE).

## Suppress
`-- pgairlock:ignore PGA006 reason="…"` on the line before the statement. A directive without a reason is reported as PGA000.

## Examples
Bad: `bad.sql`. Good: `good.sql`.
