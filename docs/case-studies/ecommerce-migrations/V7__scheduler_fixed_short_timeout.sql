-- pgairlock:no-transaction
-- Second correction of V1: identical to V2__scheduler_fixed.sql except lock_timeout is 100ms, below the 200 ms stall budget.
SET lock_timeout = '100ms';
ALTER TABLE scheduled_job_runs ADD COLUMN IF NOT EXISTS payload jsonb;
ALTER TABLE scheduled_job_runs ADD COLUMN IF NOT EXISTS queue_job_id text;
ALTER TABLE scheduled_job_runs ADD COLUMN IF NOT EXISTS queue_name text;
ALTER TABLE scheduled_job_runs ADD COLUMN IF NOT EXISTS error_stack text;
ALTER TABLE scheduled_job_runs ADD COLUMN IF NOT EXISTS duration_ms integer;
CREATE INDEX CONCURRENTLY IF NOT EXISTS scheduled_job_runs_queue_idx ON scheduled_job_runs (queue_job_id, queue_name);
