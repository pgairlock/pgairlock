-- As in the post: after a table rename, the foreign key with the out-of-date name is dropped
-- and recreated, without a lock_timeout. The referencing table is unused and nearly empty;
-- the referenced table is heavily used.
ALTER TABLE invoice_drafts DROP CONSTRAINT pro_invoices_customer_id_fkey;
ALTER TABLE invoice_drafts
  ADD CONSTRAINT invoice_drafts_customer_id_fkey
  FOREIGN KEY (customer_id) REFERENCES customers (id);
