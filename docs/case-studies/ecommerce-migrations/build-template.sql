-- Builds the lab template ecom_lab_template for docs/case-studies/ecommerce-migrations.md.
--
-- Run against the maintenance database of the local lab as the lab admin, for example:
--   docker exec -i pgairlock-lab psql -U postgres -d postgres -v ON_ERROR_STOP=1 \
--     < docs/case-studies/ecommerce-migrations/build-template.sql
--
-- Three tables shaped like the ones the studied migrations change (job runs, order lines,
-- products of a multi-tenant e-commerce platform), as they stand just before those migrations.
--   * id is bigint: pgairlock v0.1 probes read and update the sentinel row WHERE id = 0,
--     which needs an integer key. Row 0 of each table is that sentinel row.
--   * No foreign keys to tables outside this template.
-- The data is synthetic and deterministic (no random()). The template holds no functions or
-- types, so pgairlock's clone preparation can hand every relation to the least-privilege
-- rehearse role; no extra grants are needed.

\set ON_ERROR_STOP on
DROP DATABASE IF EXISTS ecom_lab_template_build;
CREATE DATABASE ecom_lab_template_build TEMPLATE template0;
\connect ecom_lab_template_build

CREATE TABLE scheduled_job_runs (
  id               bigint PRIMARY KEY,
  job_id           uuid NOT NULL,
  organization_id  uuid,
  tenant_id        uuid,
  started_at       timestamptz NOT NULL DEFAULT now(),
  finished_at      timestamptz,
  status           text NOT NULL DEFAULT 'running',
  trigger_type     text NOT NULL DEFAULT 'scheduled',
  triggered_by     uuid,
  error_message    text,
  result           jsonb
);

CREATE TABLE sales_order_lines (
  id               bigint PRIMARY KEY,
  order_id         uuid NOT NULL,
  organization_id  uuid NOT NULL,
  tenant_id        uuid NOT NULL,
  line_no          integer NOT NULL DEFAULT 0,
  kind             text NOT NULL DEFAULT 'product',
  status           text,
  product_id       uuid,
  variant_id       uuid,
  snapshot         jsonb,
  name             text,
  description      text,
  quantity         numeric(18,4) NOT NULL DEFAULT 0,
  quantity_unit    text,
  reserved_qty     numeric(18,4) NOT NULL DEFAULT 0,
  fulfilled_qty    numeric(18,4) NOT NULL DEFAULT 0,
  invoiced_qty     numeric(18,4) NOT NULL DEFAULT 0,
  returned_qty     numeric(18,4) NOT NULL DEFAULT 0,
  currency         text NOT NULL,
  unit_net         numeric(18,4) NOT NULL DEFAULT 0,
  unit_gross       numeric(18,4) NOT NULL DEFAULT 0,
  discount_amount  numeric(18,4) NOT NULL DEFAULT 0,
  discount_pct     numeric(7,4) NOT NULL DEFAULT 0,
  tax_rate         numeric(7,4) NOT NULL DEFAULT 0,
  tax_amount       numeric(18,4) NOT NULL DEFAULT 0,
  total_net        numeric(18,4) NOT NULL DEFAULT 0,
  total_gross      numeric(18,4) NOT NULL DEFAULT 0,
  options          jsonb,
  promo_code       text,
  metadata         jsonb,
  created_at       timestamptz NOT NULL,
  updated_at       timestamptz NOT NULL,
  deleted_at       timestamptz
);

CREATE TABLE catalog_products (
  id               bigint PRIMARY KEY,
  organization_id  uuid NOT NULL,
  tenant_id        uuid NOT NULL,
  name             text NOT NULL,
  description      text,
  code             text,
  currency         text,
  default_unit     text,
  attributes       jsonb,
  metadata         jsonb,
  is_active        boolean NOT NULL DEFAULT true,
  product_type     text NOT NULL DEFAULT 'simple',
  created_at       timestamptz NOT NULL,
  updated_at       timestamptz NOT NULL,
  deleted_at       timestamptz
);

-- Synthetic rows: 20 tenants with 2 organizations each; ids from 0 (sentinel) upwards.
INSERT INTO scheduled_job_runs (id, job_id, organization_id, tenant_id, started_at, finished_at, status, trigger_type, triggered_by, error_message, result)
SELECT i,
       md5('job' || (i % 500))::uuid,
       md5('org' || (i % 40))::uuid,
       md5('tenant' || (i % 20))::uuid,
       timestamptz '2026-01-01 00:00:00+00' + i * interval '10 seconds',
       timestamptz '2026-01-01 00:00:00+00' + i * interval '10 seconds' + (i % 90) * interval '1 second',
       CASE WHEN i % 50 = 0 THEN 'failed' ELSE 'completed' END,
       CASE WHEN i % 10 = 0 THEN 'manual' ELSE 'scheduled' END,
       CASE WHEN i % 10 = 0 THEN md5('user' || (i % 30))::uuid END,
       CASE WHEN i % 50 = 0 THEN 'job exceeded its timeout' END,
       jsonb_build_object('processed', i % 1000)
FROM generate_series(0, 3000000) AS i;

INSERT INTO sales_order_lines (id, order_id, organization_id, tenant_id, line_no, status, product_id, variant_id, name, quantity, quantity_unit, fulfilled_qty, invoiced_qty, currency, unit_net, unit_gross, tax_rate, tax_amount, total_net, total_gross, created_at, updated_at)
SELECT i,
       md5('order' || (i / 4))::uuid,
       md5('org' || (i % 40))::uuid,
       md5('tenant' || (i % 20))::uuid,
       i % 4 + 1,
       CASE WHEN i % 7 = 0 THEN 'fulfilled' ELSE 'open' END,
       md5('product' || (i % 100000))::uuid,
       md5('variant' || (i % 250000))::uuid,
       'Product ' || (i % 100000),
       (i % 12) + 1,
       CASE WHEN i % 5 = 0 THEN 'kg' ELSE 'pc' END,
       CASE WHEN i % 7 = 0 THEN (i % 12) + 1 ELSE 0 END,
       CASE WHEN i % 7 = 0 THEN (i % 12) + 1 ELSE 0 END,
       'EUR',
       ((i % 9000) + 100) / 100.0,
       ((i % 9000) + 100) * 1.23 / 100.0,
       23,
       ((i % 9000) + 100) * 0.23 / 100.0 * ((i % 12) + 1),
       ((i % 9000) + 100) / 100.0 * ((i % 12) + 1),
       ((i % 9000) + 100) * 1.23 / 100.0 * ((i % 12) + 1),
       timestamptz '2025-06-01 00:00:00+00' + i * interval '15 seconds',
       timestamptz '2025-06-01 00:00:00+00' + i * interval '15 seconds'
FROM generate_series(0, 2000000) AS i;

INSERT INTO catalog_products (id, organization_id, tenant_id, name, description, code, currency, default_unit, is_active, product_type, created_at, updated_at)
SELECT i,
       md5('org' || (i % 40))::uuid,
       md5('tenant' || (i % 20))::uuid,
       'Product ' || i,
       'Synthetic product ' || i || ' for the pgairlock case study',
       'P-' || lpad(i::text, 7, '0'),
       'EUR',
       'pc',
       i % 25 <> 0,
       CASE WHEN i % 10 = 0 THEN 'configurable' ELSE 'simple' END,
       timestamptz '2025-01-01 00:00:00+00' + i * interval '30 seconds',
       timestamptz '2025-01-01 00:00:00+00' + i * interval '30 seconds'
FROM generate_series(0, 1000000) AS i;

-- Indexes and constraints that exist before the studied migrations.
CREATE INDEX scheduled_job_runs_job_started_idx ON scheduled_job_runs (job_id, started_at);
CREATE INDEX scheduled_job_runs_started_idx ON scheduled_job_runs (started_at);
CREATE INDEX sales_order_lines_scope_status_idx ON sales_order_lines (organization_id, tenant_id, status);
CREATE INDEX sales_order_lines_order_scope_idx ON sales_order_lines (order_id, organization_id, tenant_id);
CREATE INDEX catalog_products_scope_idx ON catalog_products (organization_id, tenant_id);
ALTER TABLE catalog_products ADD CONSTRAINT catalog_products_scope_code_key UNIQUE (organization_id, tenant_id, code);

VACUUM ANALYZE;

\connect postgres
-- Swap the finished build in as the template (an earlier template of this name is replaced).
UPDATE pg_database SET datistemplate = false WHERE datname = 'ecom_lab_template';
DROP DATABASE IF EXISTS ecom_lab_template;
ALTER DATABASE ecom_lab_template_build RENAME TO ecom_lab_template;
ALTER DATABASE ecom_lab_template IS_TEMPLATE true ALLOW_CONNECTIONS false;
