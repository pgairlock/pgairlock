SET statement_timeout = 0;
CREATE TABLE public.customers (id integer NOT NULL, email text NOT NULL, created_at timestamp with time zone, CONSTRAINT customers_pkey PRIMARY KEY (id));
CREATE TABLE public.orders (
    id integer NOT NULL,
    customer_id integer,
    amount numeric(12,2)
);
CREATE TABLE public.refunds (id integer NOT NULL, order_id integer);
CREATE SEQUENCE public.orders_id_seq AS integer;
ALTER TABLE ONLY public.orders
    ADD CONSTRAINT orders_customer_fk FOREIGN KEY (customer_id) REFERENCES public.customers(id);
CREATE UNIQUE INDEX customers_email_idx ON public.customers USING btree (email);
CREATE INDEX orders_customer_idx ON public.orders USING btree (customer_id);
