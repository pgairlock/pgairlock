-- pgairlock:no-transaction
SET lock_timeout = '100ms';
ALTER TABLE customer_interactions ADD CONSTRAINT customer_interactions_customer_fk FOREIGN KEY (customer_id) REFERENCES customers (id) NOT VALID;
ALTER TABLE customer_interactions VALIDATE CONSTRAINT customer_interactions_customer_fk;
