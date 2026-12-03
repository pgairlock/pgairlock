-- As in the incident issue: the migration ran with a 2000 ms lock timeout and needed
-- ACCESS EXCLUSIVE on both tables (its log shows LOCK TABLE projects, deployments IN
-- ACCESS EXCLUSIVE MODE). Its class name says it drops temporary indexes and a foreign key;
-- the issue does not show those statements, so they are written here from that name.
-- pgairlock does not model LOCK TABLE: the two drops take the same ACCESS EXCLUSIVE locks.
-- pgairlock's finding, not the issue's: while the DDL waits, writes queue behind it for up
-- to its whole lock timeout.
SET lock_timeout = '2s';
DROP INDEX releases_account_id_tmp_idx;
ALTER TABLE releases DROP CONSTRAINT releases_account_id_tmp_fk;
