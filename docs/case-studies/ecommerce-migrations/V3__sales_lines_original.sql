-- Adapted from a real migration of an open-source e-commerce platform (not copied).
-- Same structure as the original (for one of the four line tables it changes): new columns,
-- a full-table backfill and a plain index, in one transaction.
ALTER TABLE sales_order_lines
  ADD COLUMN base_quantity numeric(18,6) NOT NULL DEFAULT 0,
  ADD COLUMN base_unit text,
  ADD COLUMN unit_conversion jsonb;
UPDATE sales_order_lines
   SET base_quantity = coalesce(quantity, 0), base_unit = quantity_unit
 WHERE unit_conversion IS NULL;
CREATE INDEX sales_order_lines_base_qty_idx ON sales_order_lines (organization_id, tenant_id, base_unit, base_quantity);
