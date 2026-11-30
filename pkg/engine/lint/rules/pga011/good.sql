SET lock_timeout = '100ms';
ALTER TABLE public.customers ADD COLUMN status text;
-- Backfill status in bounded batches, committing each batch, before continuing.
ALTER TABLE public.customers ADD CONSTRAINT customers_status_nn CHECK (status IS NOT NULL) NOT VALID;
ALTER TABLE public.customers VALIDATE CONSTRAINT customers_status_nn;
-- pgairlock:ignore PGA011 reason="PG 12+: validated customers_status_nn proves status is non-null"
ALTER TABLE public.customers ALTER COLUMN status SET NOT NULL;
ALTER TABLE public.customers DROP CONSTRAINT customers_status_nn;
