-- pgairlock:no-transaction
-- Third correction of V1: V7 plus DROP INDEX CONCURRENTLY IF EXISTS before the build, so a re-run after an
-- interrupted build replaces the invalid index instead of skipping it (IF NOT EXISTS alone keeps it invalid).
SET lock_timeout = '100ms';
ALTER TABLE scheduled_job_runs ADD COLUMN IF NOT EXISTS payload jsonb;
ALTER TABLE scheduled_job_runs ADD COLUMN IF NOT EXISTS queue_job_id text;
ALTER TABLE scheduled_job_runs ADD COLUMN IF NOT EXISTS queue_name text;
ALTER TABLE scheduled_job_runs ADD COLUMN IF NOT EXISTS error_stack text;
ALTER TABLE scheduled_job_runs ADD COLUMN IF NOT EXISTS duration_ms integer;
DROP INDEX CONCURRENTLY IF EXISTS scheduled_job_runs_queue_idx;
CREATE INDEX CONCURRENTLY IF NOT EXISTS scheduled_job_runs_queue_idx ON scheduled_job_runs (queue_job_id, queue_name);
