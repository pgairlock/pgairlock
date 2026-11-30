ALTER TABLE public.customers ADD COLUMN status text NOT NULL;
ALTER TABLE public.customers ALTER COLUMN name SET NOT NULL;
