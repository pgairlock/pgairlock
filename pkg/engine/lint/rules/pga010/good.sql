SET lock_timeout = '100ms';
ALTER TABLE customers DROP COLUMN legacy_code;
ALTER TABLE orders ADD COLUMN note text;
