-- pgairlock:no-transaction
-- The same change with a lock_timeout below the stall budget, as the post recommends, so a
-- long-running read on customers makes the deploy fail (retry later) instead of queueing
-- every query behind it; split into separate statements, each committing on its own, with
-- the new key added NOT VALID and validated afterwards.
SET lock_timeout = '50ms';
ALTER TABLE invoice_drafts DROP CONSTRAINT pro_invoices_customer_id_fkey;
ALTER TABLE invoice_drafts
  ADD CONSTRAINT invoice_drafts_customer_id_fkey
  FOREIGN KEY (customer_id) REFERENCES customers (id) NOT VALID;
ALTER TABLE invoice_drafts VALIDATE CONSTRAINT invoice_drafts_customer_id_fkey;
