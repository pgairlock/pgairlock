-- The same drops with a lock timeout shorter than the stall budget: behind a session that
-- holds SHARE UPDATE EXCLUSIVE (the lock a vacuum holds), each attempt gives up with 55P03
-- before writes queue past the budget, and the attempt can be retried later. Retrying is
-- the migration runner's job; this is our variant, not the fix stated in the incident issue.
SET lock_timeout = '50ms';
DROP INDEX releases_account_id_tmp_idx;
ALTER TABLE releases DROP CONSTRAINT releases_account_id_tmp_fk;
