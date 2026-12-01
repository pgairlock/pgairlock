BEGIN;
CREATE TABLE public.audit_log (id bigint PRIMARY KEY, customer_id bigint REFERENCES public.customers (id));
CREATE INDEX audit_log_customer_idx ON public.audit_log (customer_id);
SAVEPOINT s1;
ALTER TABLE public.customers ADD COLUMN audited boolean DEFAULT false;
RELEASE SAVEPOINT s1;
COMMIT;
