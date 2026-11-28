# PGA006: Missing lock_timeout before a blocking lock

Squawk-style alias: `require-timeout-settings`

## Why
A statement that needs ACCESS EXCLUSIVE or SHARE on an existing table queues behind any long transaction on that table, and every later query queues behind it (a lock convoy). Without `lock_timeout` the convoy lasts as long as the longest transaction.

## Fix
Run `SET lock_timeout = '…'` (or `SET LOCAL`) earlier in the same file, with a value below the read/write stall budget, and retry on SQLSTATE 55P03.

## Suppress
`-- pgairlock:ignore PGA006 reason="…"` on the line before the statement. A directive without a reason is reported as PGA000.

## Examples
Bad: `bad.sql`. Good: `good.sql`.
