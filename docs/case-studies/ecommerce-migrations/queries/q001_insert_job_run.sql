-- Previous application version: record a job run (written for this case study).
INSERT INTO scheduled_job_runs (id, job_id, started_at, status, trigger_type) VALUES (9000001, '00000000-0000-0000-0000-000000000001', now(), 'running', 'scheduled')
