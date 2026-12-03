# PGA012: foreign key added without NOT VALID

Squawk-style alias: `adding-foreign-key-constraint`

## Why
`ADD … FOREIGN KEY` takes SHARE ROW EXCLUSIVE on the table and on the referenced table, then checks every existing row. Writes to both tables wait for the whole scan; reads continue. An `ADD COLUMN` in the same statement raises the lock on the altered table to ACCESS EXCLUSIVE, so reads of it wait too.

A column added with an inline `REFERENCES` and no default is not flagged: every value is null and PostgreSQL skips the check. With a default, or as a generated or serial column, it is checked and flagged. An identity column is not checked by PostgreSQL either (seen on 17.12), so it is not flagged. Tables created earlier in the same file are exempt. For a table named without a schema, this holds only if no earlier statement may change what the name means or fill the table (a `search_path` change, `DROP … CASCADE`, `DO`, `SELECT`, `INSERT` and similar).

## Fix
Add the constraint with `NOT VALID`, which skips the scan, and commit. Then run `VALIDATE CONSTRAINT` in a separate transaction: it scans under SHARE UPDATE EXCLUSIVE on the table and ROW SHARE on the referenced table, so reads and writes continue. In one transaction the first lock is held until the commit, so the split gains nothing; use a file whose first line is `-- pgairlock:no-transaction`, or two files. The rule does not check this. Both steps still need a short `lock_timeout` (PGA006).

A partitioned table accepts a `NOT VALID` foreign key only on PostgreSQL 18 and later; earlier versions reject the statement. There, add the key `NOT VALID` on each partition and validate it, then add the same key on the partitioned table: PostgreSQL attaches the validated keys and does not scan again. That last statement is still flagged, so suppress it with the reason. On PostgreSQL 17 it also takes a short ACCESS EXCLUSIVE on the referenced table.

## Suppress
`-- pgairlock:ignore PGA012 reason="…"` on the line before the statement. A directive without a reason is reported as PGA000.

## Examples
Bad: `bad.sql`. Good: `good.sql`.
