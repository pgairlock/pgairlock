-- pgairlock:no-transaction
-- The same change with the index built CONCURRENTLY, and a lock_timeout so the column's
-- brief ACCESS EXCLUSIVE lock gives up instead of queueing traffic behind a long reader.
SET lock_timeout = '50ms';
ALTER TABLE events ADD COLUMN source_ref text;
CREATE INDEX CONCURRENTLY events_source_ref_request_key_idx ON events (source_ref, request_key);
