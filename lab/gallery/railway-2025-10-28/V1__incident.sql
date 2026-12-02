-- As in the incident report: a new column with an index, the index built without CONCURRENTLY.
ALTER TABLE events ADD COLUMN source_ref text;
CREATE INDEX events_source_ref_request_key_idx ON events (source_ref, request_key);
