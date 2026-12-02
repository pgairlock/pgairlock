-- Template recipe for the case railway-2025-10-28 (generic names; synthetic, deterministic data).
-- The runner runs it in a fresh database with the setting pgairlock.gallery_rows set to
-- template.rows from case.yaml, then VACUUM ANALYZE, then checks the probe prerequisites.
--   * id is bigint: the probes read and update the sentinel row WHERE id = 0.
--   * request_key is a high-cardinality text column, so an index that includes it
--     takes long enough to build to keep writes blocked well beyond the case budget.
CREATE TABLE events (
  id          bigint PRIMARY KEY,
  account_id  bigint NOT NULL,
  kind        text NOT NULL,
  request_key text NOT NULL,
  created_at  timestamptz NOT NULL
);

INSERT INTO events (id, account_id, kind, request_key, created_at)
VALUES (0, 0, 'sentinel', 'sentinel row for write probes', timestamptz '2024-01-01 00:00:00+00');

INSERT INTO events (id, account_id, kind, request_key, created_at)
SELECT g,
       1 + (g * 7919) % 50000,
       (ARRAY['deploy', 'build', 'restart', 'scale', 'webhook'])[1 + g % 5],
       md5(g::text),
       timestamptz '2024-01-01 00:00:00+00' + (g % 31536000) * interval '1 second'
FROM generate_series(1::bigint, current_setting('pgairlock.gallery_rows')::bigint) AS g;
