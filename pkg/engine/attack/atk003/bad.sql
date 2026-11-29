-- pgairlock:no-transaction
CREATE UNIQUE INDEX CONCURRENTLY customer_interactions_kind_key ON customer_interactions (kind);
