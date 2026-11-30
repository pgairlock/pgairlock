CREATE TABLE public.customers (
    id integer NOT NULL,
    email text,
    CONSTRAINT customers_pkey PRIMARY KEY (id)
);
CREATE TABLE public.orders (
    id integer NOT NULL,
    customer_id integer,
    amount integer
);
