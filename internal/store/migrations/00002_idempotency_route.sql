-- Idempotency keys are scoped by actor and the concrete route including the
-- resource id (approval spec, P-AC24).
-- +goose Up
ALTER TABLE idempotency_keys RENAME COLUMN principal TO actor;
ALTER TABLE idempotency_keys DROP CONSTRAINT idempotency_keys_pkey;
ALTER TABLE idempotency_keys ADD PRIMARY KEY (actor, route, key);
