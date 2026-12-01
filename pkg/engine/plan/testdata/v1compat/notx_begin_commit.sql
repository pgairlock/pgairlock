-- pgairlock:no-transaction
SET lock_timeout = '2s';
BEGIN;
ALTER TABLE public.customers ADD COLUMN tier text;
CREATE INDEX CONCURRENTLY customers_tier_idx ON public.customers (tier);
COMMIT;
