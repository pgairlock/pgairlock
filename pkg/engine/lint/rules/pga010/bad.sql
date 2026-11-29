SET lock_timeout = '100ms';
ALTER TABLE customers DROP COLUMN name;
ALTER TABLE customers ADD COLUMN full_name text;
