SET statement_timeout = 0;
CREATE TABLE public.customers (id integer NOT NULL, email text, legacy_code character(4), CONSTRAINT customers_pkey PRIMARY KEY (id));
CREATE TABLE public.audit_log (id bigint NOT NULL);
CREATE TABLE public.orders (
    id integer NOT NULL,
    customer_id integer,
    amount integer
);
CREATE SEQUENCE public.orders_id_seq;
ALTER TABLE ONLY public.orders
    ADD CONSTRAINT orders_amount_check CHECK (amount > 0);
CREATE INDEX customers_email_idx ON public.customers USING btree (email);
