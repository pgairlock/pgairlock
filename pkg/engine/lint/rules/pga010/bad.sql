SET lock_timeout = '2s';
ALTER TABLE customers DROP COLUMN name;
ALTER TABLE customers ADD COLUMN full_name text;
