ALTER TABLE customers ADD COLUMN tier text NOT NULL;
ALTER TABLE customers ADD CONSTRAINT customers_email_key UNIQUE (email);
