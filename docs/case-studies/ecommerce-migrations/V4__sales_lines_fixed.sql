-- pgairlock:no-transaction
-- First correction of V3: outside a transaction, lock_timeout 2s, the backfill in committed
-- batches of 5000 rows (keyset on id, so it also works with uuid keys), and the index
-- built with CREATE INDEX CONCURRENTLY.
SET lock_timeout = '2s';
ALTER TABLE sales_order_lines
  ADD COLUMN base_quantity numeric(18,6) NOT NULL DEFAULT 0,
  ADD COLUMN base_unit text,
  ADD COLUMN unit_conversion jsonb;
DO $$
DECLARE
  last_id sales_order_lines.id%TYPE;
  batch_max sales_order_lines.id%TYPE;
BEGIN
  LOOP
    SELECT max(id) INTO batch_max FROM (SELECT id FROM sales_order_lines WHERE last_id IS NULL OR id > last_id ORDER BY id LIMIT 5000) b;
    EXIT WHEN batch_max IS NULL;
    UPDATE sales_order_lines SET base_quantity = coalesce(quantity, 0), base_unit = quantity_unit
      WHERE (last_id IS NULL OR id > last_id) AND id <= batch_max AND unit_conversion IS NULL;
    last_id := batch_max;
    COMMIT;
  END LOOP;
END $$;
CREATE INDEX CONCURRENTLY sales_order_lines_base_qty_idx ON sales_order_lines (organization_id, tenant_id, base_unit, base_quantity);
