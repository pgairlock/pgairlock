CREATE TABLE public.customers (
    id integer NOT NULL,
    email text NOT NULL,
    created_at timestamp with time zone,
    CONSTRAINT customers_pkey PRIMARY KEY (id)
);
CREATE TABLE public.orders (
    id integer NOT NULL,
    customer_id integer,
    amount numeric(12,2)
);
ALTER TABLE ONLY public.orders
    ADD CONSTRAINT orders_customer_fk FOREIGN KEY (customer_id) REFERENCES public.customers(id);
CREATE INDEX orders_customer_idx ON public.orders USING btree (customer_id);
