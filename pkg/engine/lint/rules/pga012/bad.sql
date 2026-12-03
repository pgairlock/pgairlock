ALTER TABLE customer_interactions ADD CONSTRAINT customer_interactions_customer_fk FOREIGN KEY (customer_id) REFERENCES customers (id);
