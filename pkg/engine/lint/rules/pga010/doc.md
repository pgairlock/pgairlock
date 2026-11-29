# PGA010: DROP and ADD that may be a rename

Squawk-style alias: `drop-and-add-may-be-rename`

## Why
A column dropped and another added on the same table in one migration (or a table dropped and another created in the same schema) is how a rename looks when the DDL is derived from two schema dumps, for example by `pgairlock diff`. If it is a rename, the data of the dropped column or table is lost.

## Fix
If it is a rename, write it as `ALTER TABLE … RENAME COLUMN old TO new` (or `ALTER TABLE old RENAME TO new`), which keeps the data; PGA009 then describes how to roll a rename out safely. If it is not a rename, suppress this warning with a reason.

## Suppress
`-- pgairlock:ignore PGA010 reason="…"` on the line before the ADD COLUMN or CREATE TABLE. A directive without a reason is reported as PGA000.

## Examples
Bad: `bad.sql`. Good: `good.sql`.
