-- Template recipe for the case gitlab-2026-08-05 (generic names; synthetic, deterministic data).
-- The runner runs it in a fresh database with the setting pgairlock.gallery_rows set to
-- template.rows from case.yaml, then VACUUM ANALYZE, then checks the probe prerequisites.
--   * accounts stands for the incident's projects table, releases for its deployments table.
--   * releases carries a temporary index and a temporary foreign key to accounts, the objects
--     the incident migration's class name says it drops.
--   * id is bigint in both tables: the probes read and update the sentinel row WHERE id = 0.
-- The case is about lock waits, not build time, so the tables stay small.
CREATE TABLE accounts (
  id   bigint PRIMARY KEY,
  name text NOT NULL
);

CREATE TABLE releases (
  id             bigint PRIMARY KEY,
  account_id     bigint NOT NULL,
  account_id_tmp bigint,
  status         text NOT NULL,
  created_at     timestamptz NOT NULL
);

INSERT INTO accounts (id, name) VALUES (0, 'sentinel');
INSERT INTO accounts (id, name)
SELECT g, 'account ' || g
FROM generate_series(1::bigint, current_setting('pgairlock.gallery_rows')::bigint / 10) AS g;

INSERT INTO releases (id, account_id, account_id_tmp, status, created_at)
VALUES (0, 0, 0, 'sentinel', timestamptz '2024-01-01 00:00:00+00');
INSERT INTO releases (id, account_id, account_id_tmp, status, created_at)
SELECT g,
       1 + (g * 7919) % (current_setting('pgairlock.gallery_rows')::bigint / 10),
       1 + (g * 7919) % (current_setting('pgairlock.gallery_rows')::bigint / 10),
       (ARRAY['created', 'running', 'success', 'failed', 'canceled'])[1 + g % 5],
       timestamptz '2024-01-01 00:00:00+00' + (g % 31536000) * interval '1 second'
FROM generate_series(1::bigint, current_setting('pgairlock.gallery_rows')::bigint) AS g;

CREATE INDEX releases_account_id_tmp_idx ON releases (account_id_tmp);
ALTER TABLE releases ADD CONSTRAINT releases_account_id_tmp_fk
  FOREIGN KEY (account_id_tmp) REFERENCES accounts (id);
