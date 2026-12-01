-- pgairlock:no-transaction
SET lock_timeout = '2s';
CREATE INDEX CONCURRENTLY customer_interactions_customer_idx ON customer_interactions (customer_id);
