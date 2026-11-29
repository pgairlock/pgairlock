-- Adapted from a real migration of an open-source e-commerce platform (not copied).
-- Same structure as the original: five nullable columns and a plain index, in one transaction.
ALTER TABLE scheduled_job_runs ADD COLUMN IF NOT EXISTS payload jsonb;
ALTER TABLE scheduled_job_runs ADD COLUMN IF NOT EXISTS queue_job_id text;
ALTER TABLE scheduled_job_runs ADD COLUMN IF NOT EXISTS queue_name text;
ALTER TABLE scheduled_job_runs ADD COLUMN IF NOT EXISTS error_stack text;
ALTER TABLE scheduled_job_runs ADD COLUMN IF NOT EXISTS duration_ms integer;
CREATE INDEX IF NOT EXISTS scheduled_job_runs_queue_idx ON scheduled_job_runs (queue_job_id, queue_name);
