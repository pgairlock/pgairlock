-- pgairlock:no-transaction
-- First correction of V5: outside a transaction, lock_timeout 2s, the foreign key added
-- NOT VALID and validated separately, and each unique constraint built first as a unique
-- index CONCURRENTLY. The two renames are kept: no locking change makes them safe for the
-- previous application version (that needs an expand/contract change in the application).
SET lock_timeout = '2s';
CREATE TABLE catalog_option_sets (
  id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
  organization_id uuid NOT NULL,
  tenant_id uuid NOT NULL,
  code text NOT NULL,
  name text NOT NULL,
  definition jsonb NOT NULL,
  created_at timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX catalog_option_sets_scope_idx ON catalog_option_sets (organization_id, tenant_id);
ALTER TABLE catalog_option_sets ADD CONSTRAINT catalog_option_sets_scope_code_key UNIQUE (organization_id, tenant_id, code);
ALTER TABLE catalog_products DROP CONSTRAINT catalog_products_scope_code_key;
ALTER TABLE catalog_products ADD COLUMN sku text, ADD COLUMN slug text, ADD COLUMN option_set_id uuid;
ALTER TABLE catalog_products ADD CONSTRAINT catalog_products_option_set_fk
  FOREIGN KEY (option_set_id) REFERENCES catalog_option_sets (id) ON UPDATE CASCADE ON DELETE SET NULL NOT VALID;
ALTER TABLE catalog_products VALIDATE CONSTRAINT catalog_products_option_set_fk;
ALTER TABLE catalog_products RENAME COLUMN name TO title;
ALTER TABLE catalog_products RENAME COLUMN code TO subtitle;
CREATE UNIQUE INDEX CONCURRENTLY catalog_products_scope_slug_key ON catalog_products (organization_id, tenant_id, slug);
ALTER TABLE catalog_products ADD CONSTRAINT catalog_products_scope_slug_key UNIQUE USING INDEX catalog_products_scope_slug_key;
CREATE UNIQUE INDEX CONCURRENTLY catalog_products_scope_sku_key ON catalog_products (organization_id, tenant_id, sku);
ALTER TABLE catalog_products ADD CONSTRAINT catalog_products_scope_sku_key UNIQUE USING INDEX catalog_products_scope_sku_key;
