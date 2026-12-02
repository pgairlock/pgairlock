-- The same change with a lock_timeout below the stall budget, as the post recommends, so a
-- long-running read on customers makes the deploy fail (retry later) instead of queueing
-- every query behind it. The replacement is one transaction, so a timeout on any statement
-- rolls back the DROP too and the old foreign key stays in force; the new key is added NOT
-- VALID and validated in the same transaction (the referencing table is nearly empty).
SET LOCAL lock_timeout = '50ms';
ALTER TABLE invoice_drafts DROP CONSTRAINT pro_invoices_customer_id_fkey;
ALTER TABLE invoice_drafts
  ADD CONSTRAINT invoice_drafts_customer_id_fkey
  FOREIGN KEY (customer_id) REFERENCES customers (id) NOT VALID;
ALTER TABLE invoice_drafts VALIDATE CONSTRAINT invoice_drafts_customer_id_fkey;
