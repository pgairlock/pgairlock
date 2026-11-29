-- pgairlock:no-transaction
CREATE INDEX CONCURRENTLY customer_interactions_kind_idx ON customer_interactions (kind);
