-- A table created in the file, its indexes and constraints, and statements on existing tables.
CREATE TABLE public.shipments (id bigint PRIMARY KEY, order_id bigint NOT NULL, CONSTRAINT shipments_order_fk FOREIGN KEY (order_id) REFERENCES public.orders (id));
CREATE INDEX shipments_order_idx ON public.shipments (order_id);
ALTER TABLE public.shipments VALIDATE CONSTRAINT shipments_order_fk;
CREATE TABLE notes (id bigint);
CREATE INDEX notes_id_idx ON notes (id);
CREATE INDEX CONCURRENTLY orders_created_idx ON public.orders (created_at);
DROP INDEX IF EXISTS public.shipments_order_idx;
ALTER TABLE public.orders RENAME COLUMN note TO memo;
DELETE FROM public.orders WHERE id < 0;
