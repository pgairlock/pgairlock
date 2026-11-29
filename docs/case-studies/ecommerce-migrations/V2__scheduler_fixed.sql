-- pgairlock:no-transaction
-- First correction of V1: outside a transaction, a lock_timeout of 2s (the value the PGA006
-- fix text names), and the index built with CREATE INDEX CONCURRENTLY.
SET lock_timeout = '2s';
ALTER TABLE scheduled_job_runs ADD COLUMN IF NOT EXISTS payload jsonb;
ALTER TABLE scheduled_job_runs ADD COLUMN IF NOT EXISTS queue_job_id text;
ALTER TABLE scheduled_job_runs ADD COLUMN IF NOT EXISTS queue_name text;
ALTER TABLE scheduled_job_runs ADD COLUMN IF NOT EXISTS error_stack text;
ALTER TABLE scheduled_job_runs ADD COLUMN IF NOT EXISTS duration_ms integer;
CREATE INDEX CONCURRENTLY IF NOT EXISTS scheduled_job_runs_queue_idx ON scheduled_job_runs (queue_job_id, queue_name);
