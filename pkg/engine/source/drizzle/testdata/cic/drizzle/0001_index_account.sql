ALTER TABLE "ledger" ADD COLUMN "memo" text;--> statement-breakpoint
CREATE INDEX CONCURRENTLY "ledger_account_idx" ON "ledger" USING btree ("account");