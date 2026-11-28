SET lock_timeout = '50ms';
ALTER TABLE customers ADD COLUMN segment text NOT NULL DEFAULT 'none';
