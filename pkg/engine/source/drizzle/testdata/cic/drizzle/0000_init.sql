CREATE TABLE "ledger" (
	"id" serial PRIMARY KEY NOT NULL,
	"account" text NOT NULL,
	"amount" integer NOT NULL
);
