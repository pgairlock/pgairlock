-- Template recipe for the case gocardless-2015-05-27 (generic names; synthetic, deterministic data).
-- The runner runs it in a fresh database with the setting pgairlock.gallery_rows set to
-- template.rows from case.yaml, then VACUUM ANALYZE, then checks the probe prerequisites.
--   * id is bigint on both tables: the probes read and update the sentinel row WHERE id = 0.
--   * customers stands for the heavily used referenced table; it holds template.rows rows.
--   * invoice_drafts stands for the recently renamed, unused referencing table: it holds only
--     the sentinel row the probes need. Its foreign key still carries the name from before
--     the rename, which is why the migration drops and recreates it.
CREATE TABLE customers (
  id         bigint PRIMARY KEY,
  email      text NOT NULL,
  created_at timestamptz NOT NULL
);

INSERT INTO customers (id, email, created_at)
VALUES (0, 'sentinel@example.invalid', timestamptz '2024-01-01 00:00:00+00');

INSERT INTO customers (id, email, created_at)
SELECT g,
       'customer' || g || '@example.invalid',
       timestamptz '2024-01-01 00:00:00+00' + (g % 31536000) * interval '1 second'
FROM generate_series(1::bigint, current_setting('pgairlock.gallery_rows')::bigint) AS g;

CREATE TABLE invoice_drafts (
  id          bigint PRIMARY KEY,
  customer_id bigint NOT NULL,
  CONSTRAINT pro_invoices_customer_id_fkey FOREIGN KEY (customer_id) REFERENCES customers (id)
);

INSERT INTO invoice_drafts (id, customer_id) VALUES (0, 0);
