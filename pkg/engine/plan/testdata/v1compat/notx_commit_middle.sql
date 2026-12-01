-- pgairlock:no-transaction
BEGIN;
CREATE TABLE public.orders_archive (id bigint PRIMARY KEY, total numeric);
CREATE INDEX orders_archive_total_idx ON public.orders_archive (total);
COMMIT;
CREATE INDEX CONCURRENTLY orders_total_idx ON public.orders (total);
ALTER TABLE public.orders ADD COLUMN note text;
